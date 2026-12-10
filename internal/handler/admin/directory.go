package admin

import (
	"errors"
	"net/http"

	"github.com/GlassJob/job-center/internal/handler/middleware"
	"github.com/GlassJob/job-center/internal/handler/response"
	"github.com/GlassJob/job-center/internal/model"
	"github.com/GlassJob/job-center/internal/repository/mysql"
	"github.com/GlassJob/job-center/internal/service"
	"github.com/gin-gonic/gin"
)

type DirectoryHandler struct {
	Directories *service.Directories
	Store       *mysql.Store
}

func (h *DirectoryHandler) ListService(c *gin.Context) {
	list, err := h.Directories.ListService(c.Request.Context())
	if err != nil {
		response.Fail(c, http.StatusInternalServerError, 50000, "查询目录失败")
		return
	}
	response.OK(c, gin.H{"list": list})
}

func (h *DirectoryHandler) ListJobs(c *gin.Context) {
	list, err := h.Directories.ListJobs(c.Request.Context(), c.Param("serviceId"))
	if errors.Is(err, service.ErrNotFound) {
		response.Fail(c, http.StatusNotFound, 40400, "服务不存在")
		return
	}
	if err != nil {
		response.Fail(c, http.StatusInternalServerError, 50000, "查询目录失败")
		return
	}
	response.OK(c, gin.H{"list": list})
}

func (h *DirectoryHandler) CreateService(c *gin.Context) {
	var in service.CreateDirectoryInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.Fail(c, http.StatusBadRequest, 40000, "请求体无效")
		return
	}
	out, err := h.Directories.CreateService(c.Request.Context(), in)
	h.write(c, "directory.create", "job.service.manage", out, err)
}

func (h *DirectoryHandler) CreateJob(c *gin.Context) {
	var in service.CreateDirectoryInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.Fail(c, http.StatusBadRequest, 40000, "请求体无效")
		return
	}
	out, err := h.Directories.CreateJob(c.Request.Context(), c.Param("serviceId"), in)
	h.write(c, "directory.create", "job.job.manage", out, err)
}

func (h *DirectoryHandler) PatchService(c *gin.Context) {
	h.patch(c, true)
}

func (h *DirectoryHandler) PatchJob(c *gin.Context) {
	h.patch(c, false)
}

func (h *DirectoryHandler) patch(c *gin.Context, serviceTree bool) {
	var in service.PatchDirectoryInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.Fail(c, http.StatusBadRequest, 40000, "请求体无效")
		return
	}
	id := c.Param("directoryId")
	cur, err := h.Store.GetDirectory(c.Request.Context(), id)
	if errors.Is(err, mysql.ErrNotFound) {
		response.Fail(c, http.StatusNotFound, 40400, "目录不存在")
		return
	}
	if err != nil {
		response.Fail(c, http.StatusInternalServerError, 50000, "获取目录失败")
		return
	}
	if serviceTree && cur.ServiceID != nil {
		response.Fail(c, http.StatusNotFound, 40400, "目录不存在")
		return
	}
	if !serviceTree && (cur.ServiceID == nil || *cur.ServiceID != c.Param("serviceId")) {
		response.Fail(c, http.StatusNotFound, 40400, "目录不存在")
		return
	}
	out, err := h.Directories.Patch(c.Request.Context(), id, in)
	perm := "job.service.manage"
	if !serviceTree {
		perm = "job.job.manage"
	}
	h.write(c, "directory.update", perm, out, err)
}

func (h *DirectoryHandler) DeleteService(c *gin.Context) {
	h.delete(c, true)
}

func (h *DirectoryHandler) DeleteJob(c *gin.Context) {
	h.delete(c, false)
}

func (h *DirectoryHandler) delete(c *gin.Context, serviceTree bool) {
	id := c.Param("directoryId")
	cur, err := h.Store.GetDirectory(c.Request.Context(), id)
	if errors.Is(err, mysql.ErrNotFound) {
		response.Fail(c, http.StatusNotFound, 40400, "目录不存在")
		return
	}
	if err != nil {
		response.Fail(c, http.StatusInternalServerError, 50000, "获取目录失败")
		return
	}
	if serviceTree && cur.ServiceID != nil {
		response.Fail(c, http.StatusNotFound, 40400, "目录不存在")
		return
	}
	if !serviceTree && (cur.ServiceID == nil || *cur.ServiceID != c.Param("serviceId")) {
		response.Fail(c, http.StatusNotFound, 40400, "目录不存在")
		return
	}
	err = h.Directories.Delete(c.Request.Context(), id)
	perm := "job.service.manage"
	if !serviceTree {
		perm = "job.job.manage"
	}
	if err == nil {
		_ = h.Store.InsertAudit(c.Request.Context(), mysql.AuditRow{
			ClientID:     middleware.ClientID(c.Request.Context()),
			OperatorID:   middleware.OperatorID(c.Request.Context()),
			OperatorName: middleware.OperatorName(c.Request.Context()),
			Action:       "directory.delete",
			Permission:   perm,
			ResourceType: "directory",
			ResourceID:   id,
			ClientIP:     c.ClientIP(),
			Before:       cur,
			Result:       "SUCCESS",
		})
		response.OK(c, gin.H{"id": id})
		return
	}
	h.fail(c, err)
}

func (h *DirectoryHandler) write(c *gin.Context, action, perm string, out *model.Directory, err error) {
	if err != nil {
		h.fail(c, err)
		return
	}
	id := ""
	if out != nil {
		id = out.ID
	}
	_ = h.Store.InsertAudit(c.Request.Context(), mysql.AuditRow{
		ClientID:     middleware.ClientID(c.Request.Context()),
		OperatorID:   middleware.OperatorID(c.Request.Context()),
		OperatorName: middleware.OperatorName(c.Request.Context()),
		Action:       action,
		Permission:   perm,
		ResourceType: "directory",
		ResourceID:   id,
		ClientIP:     c.ClientIP(),
		After:        out,
		Result:       "SUCCESS",
	})
	response.OK(c, out)
}

func (h *DirectoryHandler) fail(c *gin.Context, err error) {
	if errors.Is(err, service.ErrInvalidInput) {
		response.Fail(c, http.StatusBadRequest, 40000, err.Error())
		return
	}
	if errors.Is(err, service.ErrNotFound) {
		response.Fail(c, http.StatusNotFound, 40400, err.Error())
		return
	}
	if errors.Is(err, service.ErrConflict) {
		response.Fail(c, http.StatusConflict, 40900, err.Error())
		return
	}
	response.Fail(c, http.StatusInternalServerError, 50000, "目录操作失败")
}
