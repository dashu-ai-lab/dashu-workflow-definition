package bootstrap

import (
	"context"
	"errors"
	"testing"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/application"
	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"
)

type stubPorts struct{}

func (stubPorts) Read(context.Context, application.Caller) (domain.Registry, error) {
	return domain.Registry{}, nil
}

func (stubPorts) AuthorizeDraft(context.Context, domain.Scope, string, string, application.Target) error {
	return nil
}

func (stubPorts) Check(context.Context, application.Caller, string, domain.Graph) (
	[]domain.Issue, []domain.Dependency, domain.Compatibility, error) {
	return nil, nil, domain.Compatibility{}, nil
}

func (stubPorts) Submit(context.Context, application.Claim) (application.Handoff, error) {
	return application.Handoff{}, nil
}

func (stubPorts) Lookup(context.Context, application.Claim) (application.Handoff, error) {
	return application.Handoff{}, nil
}

func TestModulesValidateNarrowPorts(t *testing.T) {
	ports := stubPorts{}
	cases := []struct {
		name    string
		modules Modules
		wantErr bool
	}{
		{"四端口齐备", Modules{Catalog: ports, Spaces: ports, Validation: ports, Handoff: ports}, false},
		{"缺组件目录端口", Modules{Spaces: ports, Validation: ports, Handoff: ports}, true},
		{"缺空间端口", Modules{Catalog: ports, Validation: ports, Handoff: ports}, true},
		{"缺校验端口", Modules{Catalog: ports, Spaces: ports, Handoff: ports}, true},
		{"缺交接端口", Modules{Catalog: ports, Spaces: ports, Validation: ports}, true},
		{"带类型nil", Modules{Catalog: (*stubPorts)(nil), Spaces: ports,
			Validation: ports, Handoff: ports}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.modules.Validate()
			if (err != nil) != tc.wantErr {
				t.Fatalf("期望失败=%v，得到 %v", tc.wantErr, err)
			}
			if tc.wantErr && !errors.Is(err, domain.ErrAuthUnavailable) {
				t.Fatalf("缺端口应返回已登记的授权权威不可用，得到 %v", err)
			}
		})
	}
}
