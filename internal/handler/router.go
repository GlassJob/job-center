package handler

import (
	"log/slog"
	"net/http"
	"time"

	"github.com/GlassJob/job-center/internal/config"
	"github.com/GlassJob/job-center/internal/gateway"
	"github.com/GlassJob/job-center/internal/handler/admin"
	"github.com/GlassJob/job-center/internal/handler/middleware"
	"github.com/GlassJob/job-center/internal/pkg/auth"
	"github.com/GlassJob/job-center/internal/repository/mysql"
	"github.com/GlassJob/job-center/internal/service"
	"github.com/GlassJob/job-center/internal/version"
	"github.com/gin-gonic/gin"
)

type Deps struct {
	Store           *mysql.Store
	Pepper          string
	Skew            time.Duration
	NodeID          string
	WebSocket       config.WebSocketConfig
	Log             *slog.Logger
	DefaultTimezone string
}

// App HTTP 路由与可复用的运行时依赖（供 scheduler 共用同一 Executions/Hub）。
type App struct {
	Engine           *gin.Engine
	Hub              *gateway.Hub
	Executions       *service.Executions
	Schedules        *service.Schedules
	SchedulerHandler *admin.SchedulerHandler
	OverviewHandler  *admin.OverviewHandler
}

func NewRouter(d Deps) *App {
	r := gin.New()
	r.Use(gin.Recovery(), gin.LoggerWithConfig(gin.LoggerConfig{
		SkipPaths: []string{"/health/live", "/health/ready"},
	}))
	healthOK := func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"status": "ok", "version": version.Version})
	}
	r.GET("/health/live", healthOK)
	r.GET("/health/ready", healthOK)

	authCfg := middleware.AuthConfig{
		Store:  d.Store,
		Pepper: d.Pepper,
		Skew:   d.Skew,
		Nonces: auth.NewNonceCache(10 * time.Minute),
	}
	svcACL := middleware.RequireServiceACL()
	svcWriteACL := middleware.RequireServiceWriteACL()
	jobACL := middleware.RequireJobACL(d.Store)
	unrestrictedACL := middleware.RequireUnrestrictedACL()

	services := service.NewServices(d.Store)
	directories := service.NewDirectories(d.Store)
	clients := service.NewClients(d.Store, d.Pepper)
	creds := service.NewCredentials(d.Store, d.Pepper)
	jobs := service.NewJobs(d.Store)
	states := service.NewJobStates(d.Store)
	schedules := service.NewSchedules(d.Store)
	schedules.SetDefaultTimezone(d.DefaultTimezone)
	services.SetSchedules(schedules)
	jobs.SetSchedules(schedules)
	instances := service.NewInstances(d.Store)
	audits := service.NewAudits(d.Store)
	overview := service.NewOverview(d.Store)
	exec := service.NewExecutor(d.Store, d.Pepper, d.NodeID, d.Skew)
	exec.SetDefaultTimezone(d.DefaultTimezone)
	exec.SetSchedules(schedules)
	hub := gateway.NewHub()
	executions := service.NewExecutions(d.Store, hub, d.WebSocket.LeaseTTLDuration())
	services.SetExecutions(executions)
	jobs.SetExecutions(executions)
	gw := gateway.NewServer(hub, exec, executions, d.WebSocket, d.Log)
	svcH := &admin.ServiceHandler{Services: services, Store: d.Store}
	dirH := &admin.DirectoryHandler{Directories: directories, Store: d.Store}
	cliH := &admin.ClientHandler{Clients: clients, Store: d.Store}
	credH := &admin.CredentialHandler{Credentials: creds, Store: d.Store}
	jobH := &admin.JobHandler{Jobs: jobs, Store: d.Store}
	stateH := &admin.JobStateHandler{States: states, Store: d.Store}
	schH := &admin.ScheduleHandler{Schedules: schedules, Store: d.Store}
	instH := &admin.InstanceHandler{Instances: instances}
	auditH := &admin.AuditHandler{Audits: audits}
	exH := &admin.ExecutionHandler{Executions: executions, Store: d.Store}
	ovH := &admin.OverviewHandler{Overview: overview}
	schStatusH := &admin.SchedulerHandler{Store: d.Store}

	adminAPI := r.Group("/v1/admin")
	{
		adminAPI.GET("/overview", middleware.Auth(authCfg, "job.service.view"), unrestrictedACL, ovH.Get)
		adminAPI.GET("/scheduler", middleware.Auth(authCfg, "job.schedule.view"), schStatusH.Get)
		adminAPI.POST("/scheduler/regenerate", middleware.Auth(authCfg, "job.schedule.manage"), unrestrictedACL, schStatusH.RegenerateAll)
		adminAPI.GET("/triggers/stats", middleware.Auth(authCfg, "job.schedule.view"), schH.TriggerStats)
		adminAPI.GET("/triggers", middleware.Auth(authCfg, "job.schedule.view"), schH.ListTriggers)
		adminAPI.GET("/schedules/stats", middleware.Auth(authCfg, "job.schedule.view"), schH.StatsGlobal)
		adminAPI.GET("/schedules", middleware.Auth(authCfg, "job.schedule.view"), schH.ListGlobal)
		adminAPI.GET("/jobs/stats", middleware.Auth(authCfg, "job.job.view"), jobH.Stats)
		adminAPI.GET("/jobs", middleware.Auth(authCfg, "job.job.view"), jobH.ListGlobal)
		adminAPI.GET("/execution-logs/stats", middleware.Auth(authCfg, "job.job.view"), exH.LogStats)
		adminAPI.GET("/execution-logs", middleware.Auth(authCfg, "job.job.view"), exH.SearchLogs)
		adminAPI.GET("/executions/stats", middleware.Auth(authCfg, "job.job.view"), exH.Stats)
		adminAPI.GET("/executions", middleware.Auth(authCfg, "job.job.view"), exH.List)
		adminAPI.GET("/instances", middleware.Auth(authCfg, "job.instance.view"), instH.ListGlobal)

		adminAPI.GET("/directories", middleware.Auth(authCfg, "job.service.view"), dirH.ListService)
		adminAPI.POST("/directories", middleware.Auth(authCfg, "job.service.manage"), unrestrictedACL, dirH.CreateService)
		adminAPI.PATCH("/directories/:directoryId", middleware.Auth(authCfg, "job.service.manage"), unrestrictedACL, dirH.PatchService)
		adminAPI.DELETE("/directories/:directoryId", middleware.Auth(authCfg, "job.service.manage"), unrestrictedACL, dirH.DeleteService)

		adminAPI.GET("/services", middleware.Auth(authCfg, "job.service.view"), svcH.List)
		adminAPI.GET("/services/:serviceId", middleware.Auth(authCfg, "job.service.view"), svcACL, svcH.Get)
		adminAPI.POST("/services", middleware.Auth(authCfg, "job.service.manage"), unrestrictedACL, svcH.Create)
		adminAPI.PATCH("/services/:serviceId", middleware.Auth(authCfg, "job.service.manage"), svcWriteACL, svcH.Patch)
		adminAPI.DELETE("/services/:serviceId", middleware.Auth(authCfg, "job.service.manage"), svcWriteACL, svcH.Delete)

		adminAPI.GET("/services/:serviceId/credentials", middleware.Auth(authCfg, "job.credential.view"), svcACL, credH.List)
		adminAPI.POST("/services/:serviceId/credentials", middleware.Auth(authCfg, "job.credential.manage"), svcWriteACL, credH.Create)
		adminAPI.GET("/services/:serviceId/credentials/:credentialId", middleware.Auth(authCfg, "job.credential.view"), svcACL, credH.Get)
		adminAPI.PATCH("/services/:serviceId/credentials/:credentialId", middleware.Auth(authCfg, "job.credential.manage"), svcWriteACL, credH.Patch)
		adminAPI.POST("/services/:serviceId/credentials/:credentialId/rotate", middleware.Auth(authCfg, "job.credential.manage"), svcWriteACL, credH.Rotate)
		adminAPI.DELETE("/services/:serviceId/credentials/:credentialId", middleware.Auth(authCfg, "job.credential.manage"), svcWriteACL, credH.Delete)

		adminAPI.GET("/services/:serviceId/instances", middleware.Auth(authCfg, "job.instance.view"), svcACL, instH.List)
		adminAPI.GET("/services/:serviceId/instances/:instanceId", middleware.Auth(authCfg, "job.instance.view"), svcACL, instH.Get)

		adminAPI.GET("/services/:serviceId/directories", middleware.Auth(authCfg, "job.job.view"), svcACL, dirH.ListJobs)
		adminAPI.POST("/services/:serviceId/directories", middleware.Auth(authCfg, "job.job.manage"), svcACL, dirH.CreateJob)
		adminAPI.PATCH("/services/:serviceId/directories/:directoryId", middleware.Auth(authCfg, "job.job.manage"), svcACL, dirH.PatchJob)
		adminAPI.DELETE("/services/:serviceId/directories/:directoryId", middleware.Auth(authCfg, "job.job.manage"), svcACL, dirH.DeleteJob)

		adminAPI.GET("/services/:serviceId/jobs", middleware.Auth(authCfg, "job.job.view"), svcACL, jobH.List)
		adminAPI.POST("/services/:serviceId/jobs", middleware.Auth(authCfg, "job.job.manage"), svcACL, jobH.Create)
		adminAPI.GET("/services/:serviceId/jobs/:jobId", middleware.Auth(authCfg, "job.job.view"), jobACL, jobH.Get)
		adminAPI.PATCH("/services/:serviceId/jobs/:jobId", middleware.Auth(authCfg, "job.job.manage"), jobACL, jobH.Patch)
		adminAPI.DELETE("/services/:serviceId/jobs/:jobId", middleware.Auth(authCfg, "job.job.manage"), jobACL, jobH.Delete)

		adminAPI.GET("/services/:serviceId/jobs/:jobId/executions", middleware.Auth(authCfg, "job.job.view"), jobACL, exH.ListByJob)
		adminAPI.POST("/services/:serviceId/jobs/:jobId/executions", middleware.Auth(authCfg, "job.execution.trigger", "job.job.manage"), jobACL, exH.Create)
		adminAPI.GET("/services/:serviceId/jobs/:jobId/executions/:executionId", middleware.Auth(authCfg, "job.job.view"), jobACL, exH.Get)
		adminAPI.GET("/services/:serviceId/jobs/:jobId/executions/:executionId/logs", middleware.Auth(authCfg, "job.job.view"), jobACL, exH.ListLogs)
		adminAPI.POST("/services/:serviceId/jobs/:jobId/executions/:executionId/cancel", middleware.Auth(authCfg, "job.execution.cancel", "job.job.manage"), jobACL, exH.Cancel)

		adminAPI.GET("/services/:serviceId/jobs/:jobId/states", middleware.Auth(authCfg, "job.state.view"), jobACL, stateH.List)
		adminAPI.POST("/services/:serviceId/jobs/:jobId/states", middleware.Auth(authCfg, "job.state.manage"), jobACL, stateH.Create)
		adminAPI.GET("/services/:serviceId/jobs/:jobId/states/:stateId", middleware.Auth(authCfg, "job.state.view"), jobACL, stateH.Get)
		adminAPI.PATCH("/services/:serviceId/jobs/:jobId/states/:stateId", middleware.Auth(authCfg, "job.state.manage"), jobACL, stateH.Patch)
		adminAPI.DELETE("/services/:serviceId/jobs/:jobId/states/:stateId", middleware.Auth(authCfg, "job.state.manage"), jobACL, stateH.Delete)

		adminAPI.GET("/services/:serviceId/jobs/:jobId/schedules", middleware.Auth(authCfg, "job.schedule.view"), jobACL, schH.List)
		adminAPI.POST("/services/:serviceId/jobs/:jobId/schedules", middleware.Auth(authCfg, "job.schedule.manage"), jobACL, schH.Create)
		adminAPI.GET("/services/:serviceId/jobs/:jobId/schedules/:scheduleId", middleware.Auth(authCfg, "job.schedule.view"), jobACL, schH.Get)
		adminAPI.PATCH("/services/:serviceId/jobs/:jobId/schedules/:scheduleId", middleware.Auth(authCfg, "job.schedule.manage"), jobACL, schH.Patch)
		adminAPI.DELETE("/services/:serviceId/jobs/:jobId/schedules/:scheduleId", middleware.Auth(authCfg, "job.schedule.manage"), jobACL, schH.Delete)
		adminAPI.GET("/services/:serviceId/jobs/:jobId/schedules/:scheduleId/triggers", middleware.Auth(authCfg, "job.schedule.view"), jobACL, schH.ListScheduleTriggers)
		adminAPI.POST("/services/:serviceId/jobs/:jobId/schedules/:scheduleId/regenerate", middleware.Auth(authCfg, "job.schedule.manage"), jobACL, schH.Regenerate)

		adminAPI.GET("/clients", middleware.Auth(authCfg, "job.client.view"), cliH.List)
		adminAPI.GET("/clients/:clientId", middleware.Auth(authCfg, "job.client.view"), cliH.Get)
		adminAPI.POST("/clients", middleware.Auth(authCfg, "job.client.manage"), cliH.Create)
		adminAPI.PATCH("/clients/:clientId", middleware.Auth(authCfg, "job.client.manage"), cliH.Patch)
		adminAPI.POST("/clients/:clientId/rotate", middleware.Auth(authCfg, "job.client.manage"), cliH.Rotate)
		adminAPI.POST("/clients/:clientId/revoke", middleware.Auth(authCfg, "job.client.manage"), cliH.Revoke)
		adminAPI.DELETE("/clients/:clientId", middleware.Auth(authCfg, "job.client.manage"), cliH.Delete)

		adminAPI.GET("/audits", middleware.Auth(authCfg, "job.audit.view"), auditH.List)
		adminAPI.GET("/audits/:auditId", middleware.Auth(authCfg, "job.audit.view"), auditH.Get)
	}

	r.GET("/v1/executor/ws", gw.GinHandler())
	return &App{Engine: r, Hub: hub, Executions: executions, Schedules: schedules, SchedulerHandler: schStatusH, OverviewHandler: ovH}
}
