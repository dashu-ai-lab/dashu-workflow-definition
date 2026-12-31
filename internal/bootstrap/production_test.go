package bootstrap_test

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/application"
	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/bootstrap"
	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"go.opentelemetry.io/otel/trace/noop"
)

// genericAuthority 用于证明通用授权不能替代两个专用版本授权端口。
type genericAuthority struct{ application.Authority }

func TestProductionAuthorityGate(t *testing.T) {
	testDB(t)
	role := os.Getenv("WORKFLOW_DEFINITION_TEST_RUNTIME_ROLE")
	if role == "" {
		t.Skip("WORKFLOW_DEFINITION_TEST_RUNTIME_ROLE not set")
	}
	cfg, err := pgx.ParseConfig(os.Getenv("WORKFLOW_DEFINITION_TEST_DSN"))
	if err != nil {
		t.Fatal(err)
	}
	cfg.RuntimeParams["role"] = role
	db := stdlib.OpenDB(*cfg)
	defer db.Close()
	for _, tc := range []struct {
		name   string
		mutate func(*bootstrap.ProductionAuthorities)
		want   error
		calls  int
	}{
		{"缺专用端口", func(a *bootstrap.ProductionAuthorities) {
			a.Auth = genericAuthority{authority{}}
		}, domain.ErrAuthUnavailable, 0},
		{"带类型nil", func(a *bootstrap.ProductionAuthorities) {
			var pub *publisher
			a.Publisher = pub
		}, domain.ErrAuthUnavailable, 0},
		{"缺真实就绪端口", func(a *bootstrap.ProductionAuthorities) { a.Ready = nil }, domain.ErrAuthUnavailable, 0},
		{"外部权威故障", func(a *bootstrap.ProductionAuthorities) {
			a.Ready = func(context.Context) error { return errors.New("secret") }
		}, domain.ErrAuthUnavailable, 0},
		{"全部就绪", func(*bootstrap.ProductionAuthorities) {}, nil, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			a := bootstrap.ProductionAuthorities{Auth: authority{}, Validator: authority{}, Publisher: &publisher{},
				Ready: func(context.Context) error { calls++; return nil }}
			tc.mutate(&a)
			rt, err := bootstrap.NewProductionObserved(db, a, []byte(strings.Repeat("k", 32)), noop.NewTracerProvider())
			if err == nil {
				err = rt.CheckReady(t.Context())
			}
			if !errors.Is(err, tc.want) || calls != tc.calls {
				t.Fatalf("readiness=%v calls=%d", err, calls)
			}
		})
	}
}
