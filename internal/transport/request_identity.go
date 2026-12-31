package transport

import (
	"bytes"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"net/http"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/application"
)

// requestIdentity 只从实际 TLS 握手与 ServeMux 已匹配的路径提取事实。
// 读取确切版本的路由之外不设置对象，避免把 DEBUG 凭据升级成草稿或发布权限。
// 不支持经过 TLS 终止代理转交的身份头；生产部署应保持直接服务 mTLS。
func requestIdentity(r *http.Request) application.RequestIdentity {
	var material application.RequestIdentity
	t := r.TLS
	if t == nil || t.Version != tls.VersionTLS13 || len(t.PeerCertificates) == 0 ||
		len(t.VerifiedChains) == 0 || len(t.VerifiedChains[0]) == 0 ||
		!bytes.Equal(t.VerifiedChains[0][0].Raw, t.PeerCertificates[0].Raw) {
		return material
	}
	pin := sha256.Sum256(t.PeerCertificates[0].Raw)
	material.PeerSHA256 = hex.EncodeToString(pin[:])
	workflow, version := r.PathValue("workflow_id"), r.PathValue("version_id")
	// 使用唯一实际 URL 而非仅匹配两个路径变量，发布路由也含同名变量。
	if r.Method == http.MethodGet && uuidPattern.MatchString(workflow) && uuidPattern.MatchString(version) &&
		r.URL.Path == application.Base+"/"+workflow+"/versions/"+version && r.URL.EscapedPath() == r.URL.Path &&
		r.URL.RawQuery == "" && !r.URL.ForceQuery && r.ContentLength == 0 && len(r.TransferEncoding) == 0 {
		material.Workflow, material.Version = workflow, version
	}
	return material
}
