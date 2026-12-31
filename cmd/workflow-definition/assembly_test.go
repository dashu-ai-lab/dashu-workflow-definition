package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"strings"
	"testing"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/bootstrap"
	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"

	"github.com/jackc/pgx/v5"
)

func validConfig() config {
	// 逐字段赋值而非结构体字面量，避免 go1.24 语言级别对提升字段的限制。
	database := &pgx.ConnConfig{}
	database.User = "runtime"
	return config{
		tls:            &tls.Config{ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: x509.NewCertPool()},
		cursor:         make([]byte, minCursorBytes),
		database:       database,
		scope:          domain.Scope{Tenant: "tenant-a", Environment: "env-a"},
		collector:      "https://collector.example/v1/traces",
		collectorRoots: x509.NewCertPool(),
	}
}

func stubFactory(context.Context, domain.Scope) (bootstrap.ProductionAuthorities, error) {
	return bootstrap.ProductionAuthorities{}, nil
}

func TestValidateProductionAuthority(t *testing.T) {
	cases := []struct {
		name, code, message string
		mutate              func(*config)
		factory             authorityFactory
	}{
		{"缺生产权威", "503002", "未装配生产权威", func(*config) {}, nil},
		{"缺双向TLS", "400003", "双向 TLS", func(c *config) { c.tls = nil }, stubFactory},
		{"缺客户端CA", "400003", "双向 TLS", func(c *config) { c.tls.ClientCAs = nil }, stubFactory},
		{"游标签名过短", "400003", "游标签名密钥", func(c *config) { c.cursor = []byte("short") }, stubFactory},
		{"缺运行角色", "400003", "最小权限数据库运行角色", func(c *config) { c.database = nil }, stubFactory},
		{"缺可信作用域", "400003", "可信作用域", func(c *config) { c.scope = domain.Scope{} }, stubFactory},
		{"缺追踪端点", "400003", "受控追踪端点", func(c *config) { c.collectorRoots = nil }, stubFactory},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := validConfig()
			tc.mutate(&c)
			err := Validate(c, tc.factory)
			if err == nil || !strings.Contains(err.Error(), tc.code) ||
				!strings.Contains(err.Error(), tc.message) {
				t.Fatalf("期望带码带描述的拒绝，得到 %v", err)
			}
		})
	}
}

func TestValidateAcceptsCompleteProductionConfig(t *testing.T) {
	t.Run("全部必需项齐备", func(t *testing.T) {
		if err := Validate(validConfig(), stubFactory); err != nil {
			t.Fatalf("完整配置应通过装配前校验：%v", err)
		}
	})
}
