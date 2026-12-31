package bootstrap

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/application"
	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"
)

type finishRecord struct {
	claim application.Claim
	state string
	ref   *string
}

type recoveryStore struct {
	mu      sync.Mutex
	claims  map[string]application.Claim
	fail    map[string]error
	finish  []finishRecord
	handled map[string]int
}

func (s *recoveryStore) Claim(_ context.Context, scope domain.Scope, _, _ time.Time) (
	application.Claim, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.handled == nil {
		s.handled = map[string]int{}
	}
	s.handled[scope.Tenant]++
	if err := s.fail[scope.Tenant]; err != nil {
		return application.Claim{}, err
	}
	claim, ok := s.claims[scope.Tenant]
	if !ok {
		return application.Claim{}, domain.ErrNotFound
	}
	return claim, nil
}

func (s *recoveryStore) Finish(_ context.Context, claim application.Claim, _, _ time.Time,
	state string, ref *string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.finish = append(s.finish, finishRecord{claim: claim, state: state, ref: ref})
	return nil
}

func (s *recoveryStore) counts() (map[string]int, []finishRecord) {
	s.mu.Lock()
	defer s.mu.Unlock()
	handled := map[string]int{}
	for k, v := range s.handled {
		handled[k] = v
	}
	return handled, append([]finishRecord(nil), s.finish...)
}

type recoveryAuthority struct {
	submits   int
	lookups   int
	lookup    application.Handoff
	lookupErr error
}

func (a *recoveryAuthority) Submit(_ context.Context, _ application.Claim) (
	application.Handoff, error) {
	a.submits++
	return application.Handoff{State: "CONFIRMED", Ref: "downstream-ref"}, nil
}

func (a *recoveryAuthority) Lookup(_ context.Context, _ application.Claim) (
	application.Handoff, error) {
	a.lookups++
	return a.lookup, a.lookupErr
}

func claimFor(tenant string, epoch int) application.Claim {
	return application.Claim{
		Scope:  domain.Scope{Tenant: tenant, Environment: "dev"},
		Epoch:  epoch,
		Intent: application.Intent{Key: "operation-" + tenant},
	}
}

func TestPublicationWorkerReconcilesByOriginalKey(t *testing.T) {
	cases := []struct {
		name       string
		epoch      int
		lookup     application.Handoff
		lookupErr  error
		wantSubmit int
		wantLookup int
		wantState  string
	}{
		{"首次交接提交", 1, application.Handoff{}, nil, 1, 0, "CONFIRMED"},
		{"未知结果按原键查证", 2, application.Handoff{State: "UNKNOWN"}, nil, 0, 1, "RECONCILING"},
		{"查证失败不重交", 2, application.Handoff{}, domain.ErrUnavailable, 0, 1, "RECONCILING"},
		{"已有引用却报告缺席", 2, application.Handoff{State: "ABSENT", Ref: "downstream-ref"},
			nil, 0, 1, "RECONCILING"},
		{"权威确认为受理", 2, application.Handoff{State: "CONFIRMED", Ref: "downstream-ref"},
			nil, 0, 1, "CONFIRMED"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			claim := claimFor("org", tc.epoch)
			store := &recoveryStore{claims: map[string]application.Claim{"org": claim}}
			auth := &recoveryAuthority{lookup: tc.lookup, lookupErr: tc.lookupErr}
			worker := application.PublicationWorker{Store: store, Authority: auth, Now: time.Now}
			handled, err := worker.Process(context.Background(), claim.Scope)
			if err != nil || !handled {
				t.Fatalf("期望领取并处理原意图，handled=%v err=%v", handled, err)
			}
			_, records := store.counts()
			if len(records) != 1 || records[0].state != tc.wantState ||
				records[0].claim.Intent.Key != claim.Intent.Key ||
				records[0].claim.Epoch != claim.Epoch {
				t.Fatalf("结算未按原键与原纪元：%v", records)
			}
			if auth.submits != tc.wantSubmit || auth.lookups != tc.wantLookup {
				t.Fatalf("提交=%d 查证=%d，期望 %d/%d", auth.submits, auth.lookups,
					tc.wantSubmit, tc.wantLookup)
			}
		})
	}
}

func TestRunPublicationsIsolatesScopeFailure(t *testing.T) {
	store := &recoveryStore{
		claims: map[string]application.Claim{"healthy": claimFor("healthy", 1)},
		fail:   map[string]error{"broken": domain.ErrUnavailable},
	}
	auth := &recoveryAuthority{}
	runtime := Runtime{Publications: application.PublicationWorker{
		Store: store, Authority: auth, Now: time.Now}}
	var reports int32
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		for atomic.LoadInt32(&reports) < 1 {
			time.Sleep(time.Millisecond)
		}
		cancel()
	}()
	err := runtime.runPublications(ctx, HostOptions{
		Scopes: []domain.Scope{
			{Tenant: "broken", Environment: "dev"},
			{Tenant: "healthy", Environment: "dev"},
		},
		Poll: time.Millisecond,
		Report: func(got error) {
			if errors.Is(got, domain.ErrUnavailable) {
				atomic.AddInt32(&reports, 1)
			}
		},
	})
	t.Run("取消后未确认交接不被猜测结算", func(t *testing.T) {
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("期望取消退出，得到 %v", err)
		}
		handled, records := store.counts()
		reportCount := atomic.LoadInt32(&reports)
		if handled["broken"] == 0 || handled["healthy"] == 0 || reportCount == 0 {
			t.Fatalf("故障范围不应阻断其他范围：handled=%v reports=%d", handled, reportCount)
		}
		for _, record := range records {
			if record.claim.Scope.Tenant == "broken" {
				t.Fatal("故障范围不得产生结算记录")
			}
		}
	})
}
