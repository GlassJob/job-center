package middleware

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/GlassJob/job-center/internal/model"
	"github.com/GlassJob/job-center/internal/pkg/auth"
	"github.com/GlassJob/job-center/internal/pkg/clientacl"
	"github.com/GlassJob/job-center/internal/repository/mysql"
	"github.com/gin-gonic/gin"
)

type ctxKey int

const (
	ctxClientID ctxKey = iota + 1
	ctxOperatorID
	ctxOperatorName
	ctxScopes
)

type AuthConfig struct {
	Store  *mysql.Store
	Pepper string
	Skew   time.Duration
	Nonces *auth.NonceCache
}

// Auth 校验 HMAC；requireScopes 非空时客户端需具备其中任一 scope（或 *）。
func Auth(cfg AuthConfig, requireScopes ...string) gin.HandlerFunc {
	return func(c *gin.Context) {
		clientID := c.GetHeader(auth.HeaderClientID)
		ts := c.GetHeader(auth.HeaderTimestamp)
		nonce := c.GetHeader(auth.HeaderNonce)
		opID := c.GetHeader(auth.HeaderOperatorID)
		opName := c.GetHeader(auth.HeaderOperatorName)
		sig := c.GetHeader(auth.HeaderSignature)
		if clientID == "" || ts == "" || nonce == "" || sig == "" {
			abortJSON(c, http.StatusUnauthorized, 40100, "缺少签名请求头")
			return
		}
		sec, err := strconv.ParseInt(ts, 10, 64)
		if err != nil {
			abortJSON(c, http.StatusUnauthorized, 40100, "时间戳无效")
			return
		}
		skew := cfg.Skew
		if skew <= 0 {
			skew = 5 * time.Minute
		}
		diff := time.Now().Unix() - sec
		if diff < 0 {
			diff = -diff
		}
		if diff > int64(skew/time.Second) {
			abortJSON(c, http.StatusUnauthorized, 40100, "时间戳超出允许偏差")
			return
		}
		if !cfg.Nonces.Use(clientID, nonce) {
			abortJSON(c, http.StatusUnauthorized, 40100, "nonce 重复使用")
			return
		}

		body, err := io.ReadAll(io.LimitReader(c.Request.Body, 1<<20))
		if err != nil {
			abortJSON(c, http.StatusBadRequest, 40000, "读取请求体失败")
			return
		}
		_ = c.Request.Body.Close()
		c.Request.Body = io.NopCloser(bytes.NewReader(body))

		cl, err := cfg.Store.GetClientByID(c.Request.Context(), clientID)
		if err != nil || cl.Status != "ACTIVE" {
			abortJSON(c, http.StatusUnauthorized, 40100, "未知客户端")
			return
		}
		secret, err := auth.DecryptSecret(cfg.Pepper, cl.SecretEnc)
		if err != nil {
			abortJSON(c, http.StatusUnauthorized, 40100, "客户端密钥不可用")
			return
		}
		canon, err := auth.Canonical(
			c.Request.Method, c.Request.URL.Path, c.Request.URL.RawQuery,
			clientID, ts, nonce, opID, opName, body,
		)
		if err != nil || !auth.VerifySignature(secret, canon, sig) {
			abortJSON(c, http.StatusUnauthorized, 40100, "签名校验失败")
			return
		}
		if len(requireScopes) > 0 && !hasAnyScope(cl.Scopes, requireScopes...) {
			abortJSON(c, http.StatusForbidden, 40300, "缺少权限 "+requireScopes[0])
			return
		}

		cfg.Store.TouchClientUsed(c.Request.Context(), clientID, c.ClientIP())
		ctx := c.Request.Context()
		ctx = context.WithValue(ctx, ctxClientID, clientID)
		ctx = context.WithValue(ctx, ctxOperatorID, opID)
		ctx = context.WithValue(ctx, ctxOperatorName, opName)
		ctx = context.WithValue(ctx, ctxScopes, cl.Scopes)
		ctx = clientacl.WithAllowedJobs(ctx, cl.AllowedJobs)
		c.Request = c.Request.WithContext(ctx)
		c.Next()
	}
}

func hasAnyScope(scopes []string, want ...string) bool {
	for _, s := range scopes {
		if s == "*" {
			return true
		}
		for _, w := range want {
			if s == w {
				return true
			}
		}
	}
	return false
}

func ClientID(ctx context.Context) string {
	v, _ := ctx.Value(ctxClientID).(string)
	return v
}

func OperatorID(ctx context.Context) string {
	v, _ := ctx.Value(ctxOperatorID).(string)
	return v
}

func OperatorName(ctx context.Context) string {
	v, _ := ctx.Value(ctxOperatorName).(string)
	return v
}

// AllowedJobs 返回客户端任务绑定；nil = 不限制。
func AllowedJobs(ctx context.Context) []model.ClientAllowedJob {
	return clientacl.AllowedJobsFrom(ctx)
}

// ACLFilter 从 context 构造列表过滤。
func ACLFilter(ctx context.Context) clientacl.Filter {
	return clientacl.FilterFrom(ctx)
}

func abortJSON(c *gin.Context, httpStatus, code int, msg string) {
	c.AbortWithStatusJSON(httpStatus, gin.H{"code": code, "message": msg})
}
