package bootstrap_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/application"
	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/bootstrap"
	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"
	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/infrastructure"
)

type handoffProbe struct {
	claim  application.Claim
	lookup application.Handoff
	err    error
	calls  []string
	state  string
	ref    *string
}

func (p *handoffProbe) Claim(context.Context, domain.Scope, time.Time, time.Time) (application.Claim, error) {
	return p.claim, nil
}

func (p *handoffProbe) Finish(_ context.Context, _ application.Claim, _, _ time.Time, s string, r *string) error {
	p.state, p.ref = s, r
	return nil
}

func (p *handoffProbe) Lookup(_ context.Context, c application.Claim) (application.Handoff, error) {
	p.calls = append(p.calls, "lookup:"+c.Intent.Key)
	return p.lookup, p.err
}

func (p *handoffProbe) Submit(_ context.Context, c application.Claim) (application.Handoff, error) {
	p.calls = append(p.calls, "submit:"+c.Intent.Key)
	return application.Handoff{State: "CONFIRMED", Ref: "release-operation"}, nil
}

func TestPublicationRecoveryEvidence(t *testing.T) {
	for _, tt := range []struct {
		name, state, ref string
		err              error
		want             string
		resubmit         bool
	}{
		{"unknown", "UNKNOWN", "", nil, "RECONCILING", false},
		{"generic not found", "", "", domain.ErrNotFound, "RECONCILING", false},
		{"absent with error", "ABSENT", "", domain.ErrUnavailable, "RECONCILING", false},
		{"absent conflicts with operation reference", "ABSENT", "release-operation", nil, "RECONCILING", false},
		{"verified absent", "ABSENT", "", nil, "CONFIRMED", true},
		{"already accepted", "CONFIRMED", "release-operation", nil, "CONFIRMED", false},
		{"accepted without reference", "CONFIRMED", "", nil, "RECONCILING", false},
		{"authoritative rejection", "REJECTED", "", nil, "REJECTED", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			p := &handoffProbe{
				claim:  application.Claim{Epoch: 2, Intent: application.Intent{Key: "original-key"}},
				lookup: application.Handoff{State: tt.state, Ref: tt.ref}, err: tt.err,
			}
			w := application.PublicationWorker{
				Store: p, Authority: p, Now: func() time.Time { return time.Unix(1, 0) },
			}
			processed, err := w.Process(context.Background(), domain.Scope{})
			wantCalls := "lookup:original-key"
			if tt.resubmit {
				wantCalls += ",submit:original-key"
			}
			if err != nil || !processed || p.state != tt.want || strings.Join(p.calls, ",") != wantCalls {
				t.Fatalf("processed=%t state=%s calls=%v err=%v", processed, p.state, p.calls, err)
			}
			if tt.want == "CONFIRMED" && (p.ref == nil || *p.ref != "release-operation") ||
				tt.want != "CONFIRMED" && p.ref != nil {
				t.Fatal("unexpected downstream reference")
			}
		})
	}
}

// Gates 使测试精确控制核验时间及当前授权；不修改进程全局函数，也不模拟数据库。
type gates struct {
	authority
	revoked         atomic.Bool
	mode            string
	entered, resume chan struct{}
}

func (g *gates) Authorize(ctx context.Context, c application.Caller, action string, target application.Target) error {
	if g.revoked.Load() {
		return domain.ErrDenied
	}
	return g.authority.Authorize(ctx, c, action, target)
}

func (g *gates) Check(ctx context.Context, c application.Caller, mode string, graph domain.Graph) (
	[]domain.Issue, []domain.Dependency, domain.Compatibility, error) {
	switch g.mode {
	case "outage":
		return nil, nil, domain.Compatibility{}, domain.ErrUnavailable
	case "invalid":
		issues := []domain.Issue{{Severity: "ERROR", Path: "/nodes", Message: "节点能力不允许"}}
		return issues, nil, domain.Compatibility{}, nil
	case "pause":
		close(g.entered)
		select {
		case <-g.resume:
		case <-ctx.Done():
			return nil, nil, domain.Compatibility{}, ctx.Err()
		}
	}
	return g.authority.Check(ctx, c, mode, graph)
}

func createDraft(t *testing.T, h http.Handler, key string) (domain.Draft, string) {
	t.Helper()
	body := `{"name":"测试流程","owner_ref":"team","initial_dsl":` + initial + `}`
	w := call(h, "POST", b, "bff", key, "", body)
	status(t, w, 201)
	return data[struct {
		Draft domain.Draft `json:"draft"`
	}](t, w).Draft, w.Header().Get("ETag")
}

func TestSealNegative(t *testing.T) {
	db := testDB(t)
	for _, tt := range []struct {
		name, mode                 string
		validateStatus, sealStatus int
	}{
		{"unavailable authority", "outage", 503, 503},
		{"invalid graph", "invalid", 200, 409},
	} {
		t.Run(tt.name, func(t *testing.T) {
			g := &gates{mode: tt.mode}
			rt, err := bootstrap.New(db, g, g, &publisher{}, []byte(strings.Repeat("a", 32)))
			if err != nil {
				t.Fatal(err)
			}
			d, tag := createDraft(t, rt.Handler, tt.mode)
			p := b + "/" + d.ID
			w := call(rt.Handler, "POST", p+"/validations", "bff", "", "",
				`{"revision":"1","mode":"DEBUG"}`)
			status(t, w, tt.validateStatus)
			if tt.validateStatus == 200 && data[application.Validation](t, w).Valid {
				t.Fatal("invalid graph accepted")
			}
			w = call(rt.Handler, "POST", p+"/versions", "bff", "seal-"+tt.mode, tag,
				`{"revision":"1","purpose":"DEBUG"}`)
			status(t, w, tt.sealStatus)
			assertNoVersions(t, rt.Handler, p)
		})
	}
}

func assertNoVersions(t *testing.T, h http.Handler, path string) {
	t.Helper()
	w := call(h, "GET", path+"/versions", "bff", "", "", "")
	status(t, w, 200)
	if n := len(data[struct {
		Items []domain.VersionSummary `json:"items"`
	}](t, w).Items); n != 0 {
		t.Fatalf("unexpected versions: %d", n)
	}
}

func TestSealRevisionRace(t *testing.T) {
	db := testDB(t)
	g := &gates{mode: "pause", entered: make(chan struct{}), resume: make(chan struct{})}
	rt, err := bootstrap.New(db, g, g, &publisher{}, []byte(strings.Repeat("a", 32)))
	if err != nil {
		t.Fatal(err)
	}
	d, tag := createDraft(t, rt.Handler, "create-race")
	p := b + "/" + d.ID
	result := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		result <- call(rt.Handler, "POST", p+"/versions", "bff", "seal-race", tag,
			`{"revision":"1","purpose":"DEBUG"}`)
	}()
	defer func() {
		select {
		case <-g.resume:
		default:
			close(g.resume)
		}
	}()
	select {
	case <-g.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("seal did not enter validation")
	}
	payload := `{"dsl":` + string(d.DSL) + `,"layout":{"viewport":{"x":0,"y":0,"zoom":1}}}`
	w := call(rt.Handler, "PUT", p+"/draft", "bff", "save-race", tag, payload)
	status(t, w, 200)
	close(g.resume)
	select {
	case w = <-result:
		status(t, w, 412)
	case <-time.After(5 * time.Second):
		t.Fatal("seal did not finish")
	}
	assertNoVersions(t, rt.Handler, p)
}

func TestRevokedReplayAndCursor(t *testing.T) {
	db := testDB(t)
	g := &gates{}
	rt, err := bootstrap.New(db, g, g, &publisher{}, []byte(strings.Repeat("a", 32)))
	if err != nil {
		t.Fatal(err)
	}
	d, tag := createDraft(t, rt.Handler, "create-a")
	_, _ = createDraft(t, rt.Handler, "create-b")
	p := b + "/" + d.ID
	payload := `{"dsl":` + string(d.DSL) + `,"layout":{}}`
	w := call(rt.Handler, "PUT", p+"/draft", "bff", "save-once", tag, payload)
	status(t, w, 200)
	w = call(rt.Handler, "GET", b+"?limit=1", "bff", "", "", "")
	status(t, w, 200)
	page := data[struct {
		Next *string `json:"next_cursor"`
	}](t, w)
	if page.Next == nil {
		t.Fatal("missing next cursor")
	}
	for _, tt := range []struct {
		name, token, query string
		want               int
	}{
		{"same caller", "bff", "", 200},
		{"another environment", "other", "", 400},
		{"changed filter", "bff", "&status=ARCHIVED", 400},
	} {
		t.Run(tt.name, func(t *testing.T) {
			url := b + "?limit=1&cursor=" + *page.Next + tt.query
			status(t, call(rt.Handler, "GET", url, tt.token, "", "", ""), tt.want)
		})
	}
	g.revoked.Store(true)
	status(t, call(rt.Handler, "PUT", p+"/draft", "bff", "save-once", tag, payload), 403)
	status(t, call(rt.Handler, "GET", p+"/draft", "bff", "", "", ""), 404)
}

func TestPublicationLeaseFencing(t *testing.T) {
	db := testDB(t)
	rt, err := bootstrap.New(db, authority{}, authority{}, &publisher{}, []byte(strings.Repeat("a", 32)))
	if err != nil {
		t.Fatal(err)
	}
	d, tag := createDraft(t, rt.Handler, "create-lease")
	p := b + "/" + d.ID
	w := call(rt.Handler, "POST", p+"/versions", "bff", "seal-lease", tag,
		`{"revision":"1","purpose":"RELEASE_CANDIDATE"}`)
	status(t, w, 201)
	w = call(rt.Handler, "POST", w.Header().Get("Location")+"/publications", "bff", "publish-lease", "",
		`{"reason":"测试领取纪元","release_target_ref":"test-target"}`)
	status(t, w, 202)
	store := infrastructure.Postgres{DB: db}
	scope := domain.Scope{Tenant: "org", Environment: "dev"}
	ctx := context.Background()
	now := time.Now().UTC().Add(time.Second)
	first, err := store.Claim(ctx, scope, now, now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.Claim(ctx, scope, now.Add(time.Second), now.Add(time.Minute))
	if !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("unexpired lease claimed: %v", err)
	}
	now = now.Add(2 * time.Minute)
	second, err := store.Claim(ctx, scope, now, now.Add(time.Minute))
	if err != nil || second.Epoch != first.Epoch+1 || second.Intent.Key != first.Intent.Key {
		t.Fatalf("invalid recovery claim: %v", err)
	}
	ref := "confirmed-operation"
	if err = store.Finish(ctx, second, now, now, "CONFIRMED", &ref); err != nil {
		t.Fatal(err)
	}
	if err = store.Finish(ctx, first, now, now, "REJECTED", nil); !errors.Is(err, domain.ErrState) {
		t.Fatalf("stale worker accepted: %v", err)
	}
	w = call(rt.Handler, "GET", w.Header().Get("Location"), "bff", "", "", "")
	status(t, w, 200)
	r := data[domain.Receipt](t, w)
	if r.State != "CONFIRMED" || r.Downstream == nil || *r.Downstream != ref {
		t.Fatal("stale worker overwrote authoritative handoff")
	}
}
