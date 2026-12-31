package bootstrap

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"
)

// HostOptions 由部署方提供固定作用域及轮询频率，而不是将 HTTP 来访者的作用域加入后台队列。
// Report 只接收非敏感分类，必须快速返回；完整跨域审计仍由正式权威适配器提供。
type HostOptions struct {
	Scopes []domain.Scope
	Poll   time.Duration
	Report func(error)
	TLS    *tls.Config
}

// Serve 在本地角色与迁移就绪之后启动 HTTP 和发布恢复。只能通过 New 创建的 Runtime 启动；
// 不提供默认权威适配器，同一 Runtime 不允许并发启动多个宿主。
func (r Runtime) Serve(ctx context.Context, listener net.Listener, option HostOptions) error {
	if listener == nil {
		return domain.ErrInput
	}
	defer listener.Close()
	if r.serving == nil || r.Handler == nil || !validHost(option) || !r.serving.CompareAndSwap(false, true) {
		return domain.ErrInput
	}
	defer r.serving.Store(false)
	secure, err := secureListener(listener, option.TLS)
	if err != nil {
		return err
	}
	if err = r.CheckReady(ctx); err != nil {
		return err
	}
	// 复制配置，避免运行时外部调用方修改 scope 列表造成数据竞争或越权扫描。
	option.Scopes = append([]domain.Scope(nil), option.Scopes...)
	return r.serveReady(ctx, secure, option)
}

// validHost 限制单实例扫描的范围和周期，拒绝重复范围及不透明引用中的空白配置。
func validHost(o HostOptions) bool {
	if len(o.Scopes) == 0 || len(o.Scopes) > 64 || o.Poll < 100*time.Millisecond ||
		o.Poll > time.Minute || o.Report == nil {
		return false
	}
	seen := map[domain.Scope]bool{}
	for _, s := range o.Scopes {
		if s.Tenant == "" || s.Environment == "" || len(s.Tenant) > 256 || len(s.Environment) > 256 ||
			seen[s] || strings.TrimSpace(s.Tenant) != s.Tenant ||
			strings.TrimSpace(s.Environment) != s.Environment {
			return false
		}
		seen[s] = true
	}
	return true
}

// secureListener 非回环 TCP 必须有 TLS；不使用系统代理或任意请求头来证明连接可信。
// 回环明文仅用于隔离本地联调，HTTP 请求仍必须经过相同业务鉴权。
func secureListener(listener net.Listener, config *tls.Config) (net.Listener, error) {
	if config != nil {
		cfg := config.Clone()
		if len(cfg.Certificates) == 0 && cfg.GetCertificate == nil && cfg.GetConfigForClient == nil {
			return nil, domain.ErrInput
		}
		if cfg.MinVersion < tls.VersionTLS12 {
			cfg.MinVersion = tls.VersionTLS12
		}
		return tls.NewListener(listener, cfg), nil
	}
	addr, ok := listener.Addr().(*net.TCPAddr)
	if !ok || !addr.IP.IsLoopback() {
		return nil, domain.ErrDenied
	}
	return listener, nil
}

// hostHandler 将内部健康检查与业务 HTTP 区分；就绪接口仅暴露布尔状态，不回显数据库错误。
func (r Runtime) hostHandler() http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusOK)
	})
	m.HandleFunc("GET /readyz", func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if r.CheckReady(req.Context()) != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
	})
	m.Handle("/", r.Handler)
	return m
}

// serveReady 管理两个受控循环，任一意外退出均停止另一方；HTTP 停机有界，不等待无限网络调用。
// 取消后尚未确认的发布交接继续由数据库租约和原键完成恢复，不猜测结果。
func (r Runtime) serveReady(ctx context.Context, listener net.Listener, option HostOptions) error {
	work, cancel := context.WithCancel(ctx)
	defer cancel()
	server := &http.Server{Handler: r.hostHandler(), ReadHeaderTimeout: 3 * time.Second,
		ReadTimeout: 8 * time.Second, WriteTimeout: 12 * time.Second,
		IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16 << 10}
	httpDone, workerDone := make(chan error, 1), make(chan error, 1)
	go func() { httpDone <- server.Serve(listener) }()
	go func() { workerDone <- r.runPublications(work, option) }()
	var cause error
	select {
	case <-ctx.Done():
	case cause = <-httpDone:
		httpDone = nil
	case cause = <-workerDone:
		workerDone = nil
	}
	cancel()
	deadline, stop := context.WithTimeout(context.Background(), 5*time.Second)
	defer stop()
	if err := server.Shutdown(deadline); err != nil {
		_ = server.Close()
		return errors.Join(cause, err)
	}
	for httpDone != nil || workerDone != nil {
		select {
		case err := <-httpDone:
			httpDone = nil
			if !errors.Is(err, http.ErrServerClosed) {
				cause = errors.Join(cause, err)
			}
		case err := <-workerDone:
			workerDone = nil
			if !errors.Is(err, context.Canceled) {
				cause = errors.Join(cause, err)
			}
		case <-deadline.Done():
			return errors.Join(cause, deadline.Err())
		}
	}
	if cause == http.ErrServerClosed || cause == context.Canceled {
		return nil
	}
	return cause
}

// runPublications 每轮最多从每个范围领取一条，故障不阻塞其他范围的后续轮次。
// 领取之前检查关闭信号；已领取操作的网络和写回由 PublicationWorker 的租约保护。
func (r Runtime) runPublications(ctx context.Context, option HostOptions) error {
	ticker := time.NewTicker(option.Poll)
	defer ticker.Stop()
	for {
		for _, scope := range option.Scopes {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if _, err := r.Publications.Process(ctx, scope); err != nil && ctx.Err() == nil {
				option.Report(domain.ErrUnavailable)
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}
