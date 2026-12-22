package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestCommandRejectsMissingAuthorities(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		code int
		want string
	}{
		{"无法默认启动", nil, 1, "未装配生产权威"},
		{"非法启动参数", []string{"--unknown"}, 2, "用法"},
		{"静态检查不需要权威", []string{"--check-config"}, 2, "LISTEN"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out, stderr bytes.Buffer
			got := entry(tc.args, func(string) string { return "" }, &out, &stderr, nil)
			if got != tc.code || !strings.Contains(stderr.String(), tc.want) {
				t.Fatalf("code=%d msg=%s", got, stderr.String())
			}
		})
	}
}

func TestDatabaseConfig(t *testing.T) {
	for _, tc := range []struct {
		name, dsn string
		ok        bool
	}{
		{"Unix专用连接", "postgres://runtime@/definition?host=/tmp&sslmode=disable", true},
		{"TCP校验型TLS", "postgres://runtime@localhost/definition?sslmode=verify-full", true},
		{"TCP明文", "postgres://runtime@localhost/definition?sslmode=disable", false},
		{"不校验主机", "postgres://runtime@localhost/definition?sslmode=require", false},
		{"多主机", "postgres://runtime@localhost,other/definition?sslmode=verify-full", false},
		{"重复参数", "postgres://runtime@localhost/definition?sslmode=verify-full&sslmode=disable", false},
		{"环境覆盖", "postgres://runtime@localhost/definition?sslmode=verify-full&options=-crole=owner", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := databaseConfig(tc.dsn)
			if (err == nil) != tc.ok {
				t.Fatalf("config accepted=%v want=%v", err == nil, tc.ok)
			}
		})
	}
}
