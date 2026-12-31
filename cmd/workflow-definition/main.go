package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"net/url"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/bootstrap"
	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
)

// deploymentAuthorities 只在部署构建显式接入真实拥有者时赋值。
// 未接入权威的默认二进制不能启动，仅允许静态配置校验。
type authorityFactory func(context.Context, domain.Scope) (bootstrap.ProductionAuthorities, error)

var deploymentAuthorities authorityFactory
var missingAuthorities = errors.New("未装配生产权威，拒绝启动")

const prefix = "DASHU_WORKFLOW_DEFINITION_"

type config struct {
	address        string
	database       *pgx.ConnConfig
	tls            *tls.Config
	scope          domain.Scope
	cursor         []byte
	collector      string
	collectorRoots *x509.CertPool
	sample         float64
}

func main() { os.Exit(entry(os.Args[1:], os.Getenv, os.Stdout, os.Stderr, deploymentAuthorities)) }

// entry 分离静态校验与生产启动；错误只报告固定分类，不输出密钥、DSN 或上游原始错误。
func entry(args []string, env func(string) string, out, stderr io.Writer, factory authorityFactory) int {
	check := len(args) == 1 && args[0] == "--check-config"
	if !check && len(args) != 0 {
		fmt.Fprintln(stderr, "用法：workflow-definition [--check-config]")
		return 2
	}
	if !check && factory == nil {
		fmt.Fprintln(stderr, missingAuthorities)
		return 1
	}
	c, err := Load(env)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	if check {
		fmt.Fprintln(out, "静态配置校验通过；未连接权威、不代表已就绪")
		return 0
	}
	// production 先做权威与角色围栏强校验，通过才允许进入组合根装配。
	if err = Validate(c, factory); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err = assemble(ctx, c, factory, stderr); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	return 0
}

// Load 要求显式作用域和 TLS，不接受默认生产环境、匿名连接或明文监听。
// 静态检查只读取部署提供的文件，不联网、不建立数据库连接或监听。
func Load(env func(string) string) (config, error) {
	get := func(field string) string { return env(prefix + field) }
	var c config
	var err error
	c.address = get("LISTEN")
	a, err := netip.ParseAddrPort(c.address)
	if err != nil || a.Port() == 0 || a.Addr().Zone() != "" {
		return config{}, invalid("LISTEN")
	}
	c.scope = domain.Scope{Tenant: get("TENANT_ID"), Environment: get("ENVIRONMENT_REF")}
	if !safeScope(c.scope.Tenant) || !safeScope(c.scope.Environment) {
		return config{}, invalid("TENANT_ID / ENVIRONMENT_REF")
	}
	c.database, err = databaseConfig(get("DATABASE_DSN"))
	if err != nil {
		return config{}, err
	}
	c.tls, err = listenerTLS(get("TLS_CERT"), get("TLS_KEY"), get("CLIENT_CA"))
	if err != nil {
		return config{}, err
	}
	c.cursor, err = base64.RawURLEncoding.DecodeString(get("CURSOR_KEY"))
	if err != nil || len(c.cursor) < 32 || len(c.cursor) > 64 {
		return config{}, invalid("CURSOR_KEY")
	}
	c.collector = get("OTLP_ENDPOINT")
	u, err := url.Parse(c.collector)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.Path != "/v1/traces" || u.User != nil ||
		u.Opaque != "" || u.RawPath != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return config{}, invalid("OTLP_ENDPOINT")
	}
	c.collectorRoots, err = loadRoots(get("OTLP_CA"))
	if err != nil {
		return config{}, invalid("OTLP_CA")
	}
	c.sample, err = strconv.ParseFloat(get("TRACE_SAMPLE_RATIO"), 64)
	if err != nil || !(c.sample > 0 && c.sample <= 1) {
		return config{}, invalid("TRACE_SAMPLE_RATIO")
	}
	return c, nil
}

// databaseConfig 只允许固定 PostgreSQL 地址与校验型 TLS；明确 Unix socket 可免 TLS。
// 防止多主机 fallback、应用名或任意连接参数改变实际使用的数据库角色与安全行为。
func databaseConfig(raw string) (*pgx.ConnConfig, error) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") ||
		u.User == nil || u.User.Username() == "" || len(u.EscapedPath()) < 2 || u.Fragment != "" {
		return nil, invalid("DATABASE_DSN")
	}
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return nil, invalid("DATABASE_DSN")
	}
	for name, values := range q {
		if len(values) != 1 || !dbParameter(name) {
			return nil, invalid("DATABASE_DSN")
		}
	}
	host := u.Hostname()
	if q.Has("host") {
		if u.Host != "" || !strings.HasPrefix(q.Get("host"), "/") {
			return nil, invalid("DATABASE_DSN")
		}
		host = q.Get("host")
	}
	unix := strings.HasPrefix(host, "/")
	if host == "" || strings.Contains(host, ",") || (unix && q.Get("sslmode") != "disable") ||
		(!unix && q.Get("sslmode") != "verify-full") {
		return nil, invalid("DATABASE_DSN")
	}
	c, err := pgx.ParseConfig(raw)
	if err != nil || len(c.Fallbacks) != 0 || c.Host != host || c.User != u.User.Username() {
		return nil, invalid("DATABASE_DSN")
	}
	if !unix {
		if c.TLSConfig == nil || c.TLSConfig.InsecureSkipVerify || c.TLSConfig.ServerName != host {
			return nil, invalid("DATABASE_DSN")
		}
		c.TLSConfig.MinVersion = tls.VersionTLS12
	}
	c.ConnectTimeout = 3 * time.Second
	return c, nil
}

func dbParameter(s string) bool {
	switch s {
	case "host", "port", "sslmode", "sslrootcert", "sslcert", "sslkey":
		return true
	}
	return false
}

// listenerTLS 要求双向 TLS；连接认证仍由真实 Identity 权威核对服务与员工委托。
func listenerTLS(cert, key, ca string) (*tls.Config, error) {
	pair, err := tls.LoadX509KeyPair(cert, key)
	if err != nil {
		return nil, invalid("TLS_CERT / TLS_KEY")
	}
	roots, err := loadRoots(ca)
	if err != nil {
		return nil, invalid("CLIENT_CA")
	}
	return &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{pair},
		ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: roots}, nil
}

func loadRoots(path string) (*x509.CertPool, error) {
	pem, err := os.ReadFile(path)
	roots := x509.NewCertPool()
	if err != nil || !roots.AppendCertsFromPEM(pem) {
		return nil, domain.ErrInput
	}
	return roots, nil
}

func safeScope(s string) bool {
	return s != "" && len(s) <= 256 && strings.TrimSpace(s) == s && !strings.ContainsAny(s, "\r\n\t")
}
func invalid(field string) error { return fmt.Errorf("配置无效：%s%s", prefix, field) }

// assemble 先装配真实权威、最小权限数据库及追踪，再启动宿主；缺一项均不监听。
// 进程仅使用运行角色，不执行迁移，不从 factory 接收数据库或监听配置。
func assemble(ctx context.Context, c config, factory authorityFactory, stderr io.Writer) error {
	if factory == nil {
		return missingAuthorities
	}
	setup, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	a, err := factory(setup, c.scope)
	if err != nil || setup.Err() != nil {
		return missingAuthorities
	}
	db := stdlib.OpenDB(*c.database)
	defer db.Close()
	db.SetMaxOpenConns(8)
	db.SetMaxIdleConns(4)
	db.SetConnMaxIdleTime(time.Minute)
	provider, err := bootstrap.NewOTLPTracer(setup, c.collector, c.collectorRoots, c.sample)
	if err != nil {
		return domain.ErrUnavailable
	}
	defer func() {
		closeCtx, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		_ = provider.Shutdown(closeCtx)
	}()
	runtime, err := bootstrap.NewProductionObserved(db, a, c.cursor, provider)
	if err != nil {
		return missingAuthorities
	}
	if err = runtime.CheckReady(setup); err != nil {
		return err
	}
	cancel()
	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", c.address)
	if err != nil {
		return errors.New("无法建立 Definition 监听")
	}
	return runtime.Serve(ctx, listener, bootstrap.HostOptions{
		Scopes: []domain.Scope{c.scope}, Poll: time.Second, TLS: c.tls,
		Report: func(error) { fmt.Fprintln(stderr, "发布恢复依赖不可用，保留待核对意图") },
	})
}
