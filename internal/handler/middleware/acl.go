package middleware

import (
	"net/http"

	"github.com/GlassJob/job-center/internal/pkg/clientacl"
	"github.com/GlassJob/job-center/internal/repository/mysql"
	"github.com/gin-gonic/gin"
)

// RequireUnrestrictedACL 受限客户端（allowed_jobs != null）禁止访问全站聚合写/读。
func RequireUnrestrictedACL() gin.HandlerFunc {
	return func(c *gin.Context) {
		if !clientacl.Unrestricted(AllowedJobs(c.Request.Context())) {
			abortJSON(c, http.StatusForbidden, 40300, "受限客户端不能访问该接口")
			return
		}
		c.Next()
	}
}

// RequireServiceACL 校验路径 :serviceId 是否在绑定中。
func RequireServiceACL() gin.HandlerFunc {
	return func(c *gin.Context) {
		sid := c.Param("serviceId")
		if sid == "" {
			c.Next()
			return
		}
		if !clientacl.ServiceAllowed(AllowedJobs(c.Request.Context()), sid) {
			abortJSON(c, http.StatusForbidden, 40300, "无权访问该服务")
			return
		}
		c.Next()
	}
}

// RequireServiceWriteACL 服务级写：需整服务绑定（job_codes null）。
func RequireServiceWriteACL() gin.HandlerFunc {
	return func(c *gin.Context) {
		sid := c.Param("serviceId")
		if sid == "" {
			c.Next()
			return
		}
		bindings := AllowedJobs(c.Request.Context())
		if !clientacl.ServiceAllowed(bindings, sid) {
			abortJSON(c, http.StatusForbidden, 40300, "无权访问该服务")
			return
		}
		if !clientacl.ServiceWriteAllowed(bindings, sid) {
			abortJSON(c, http.StatusForbidden, 40300, "有限任务绑定不能管理该服务级资源")
			return
		}
		c.Next()
	}
}

// RequireJobACL 校验 :serviceId + :jobId 对应任务 code 是否允许。
func RequireJobACL(store *mysql.Store) gin.HandlerFunc {
	return func(c *gin.Context) {
		sid := c.Param("serviceId")
		jid := c.Param("jobId")
		if sid == "" || jid == "" {
			c.Next()
			return
		}
		bindings := AllowedJobs(c.Request.Context())
		if clientacl.Unrestricted(bindings) {
			c.Next()
			return
		}
		if !clientacl.ServiceAllowed(bindings, sid) {
			abortJSON(c, http.StatusForbidden, 40300, "无权访问该服务")
			return
		}
		job, err := store.GetJob(c.Request.Context(), sid, jid)
		if err != nil {
			// 不存在交给业务 handler 返回 404
			c.Next()
			return
		}
		if !clientacl.JobAllowed(bindings, sid, job.Code) {
			abortJSON(c, http.StatusForbidden, 40300, "无权访问该任务")
			return
		}
		c.Next()
	}
}
