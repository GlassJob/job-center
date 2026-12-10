package admin

import (
	"net/http"
	"strings"
	"time"

	"github.com/GlassJob/job-center/internal/handler/response"
	"github.com/GlassJob/job-center/internal/model"
	"github.com/GlassJob/job-center/internal/scheduler"
	"github.com/GlassJob/job-center/internal/service"
	"github.com/gin-gonic/gin"
)

type OverviewHandler struct {
	Overview  *service.Overview
	Scheduler *scheduler.Scheduler
}

func disabledSchedulerStatus() scheduler.Status {
	loop := scheduler.LoopStatus{Phase: scheduler.PhaseDisabled}
	return scheduler.Status{
		Enabled:  false,
		Claim:    loop,
		Generate: loop,
		Queued:   loop,
	}
}

func parseOverviewTime(name, raw string) (*time.Time, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	t, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		t, err = time.Parse(time.RFC3339, raw)
	}
	if err != nil {
		return nil, err
	}
	t = t.UTC()
	return &t, nil
}

func (h *OverviewHandler) Get(c *gin.Context) {
	from, err := parseOverviewTime("from", c.Query("from"))
	if err != nil {
		response.Fail(c, http.StatusBadRequest, 40000, "from 须为 RFC3339 时间")
		return
	}
	to, err := parseOverviewTime("to", c.Query("to"))
	if err != nil {
		response.Fail(c, http.StatusBadRequest, 40000, "to 须为 RFC3339 时间")
		return
	}
	if from != nil && to != nil && !from.Before(*to) {
		response.Fail(c, http.StatusBadRequest, 40000, "开始时间必须早于结束时间")
		return
	}
	v, err := h.Overview.Get(c.Request.Context(), from, to)
	if err != nil {
		response.Fail(c, http.StatusInternalServerError, 50000, "获取概览失败")
		return
	}
	sch := disabledSchedulerStatus()
	if h.Scheduler != nil {
		sch = h.Scheduler.Status()
	}
	response.OK(c, struct {
		model.Overview
		Scheduler scheduler.Status `json:"scheduler"`
	}{Overview: *v, Scheduler: sch})
}
