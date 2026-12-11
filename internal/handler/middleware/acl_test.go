package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/GlassJob/job-center/internal/model"
	"github.com/GlassJob/job-center/internal/pkg/clientacl"
	"github.com/gin-gonic/gin"
)

func init() {
	gin.SetMode(gin.TestMode)
}

func withAllowedJobs(bindings []model.ClientAllowedJob) gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx := clientacl.WithAllowedJobs(c.Request.Context(), bindings)
		c.Request = c.Request.WithContext(ctx)
		c.Next()
	}
}

func doGET(r http.Handler, path string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	r.ServeHTTP(w, req)
	return w
}

func TestRequireUnrestrictedACL(t *testing.T) {
	ok := gin.New()
	ok.GET("/overview", withAllowedJobs(nil), RequireUnrestrictedACL(), func(c *gin.Context) {
		c.Status(http.StatusOK)
	})
	if w := doGET(ok, "/overview"); w.Code != http.StatusOK {
		t.Fatalf("unrestricted want 200, got %d body=%s", w.Code, w.Body.String())
	}

	deny := gin.New()
	deny.GET("/overview", withAllowedJobs([]model.ClientAllowedJob{{ServiceID: "s1"}}), RequireUnrestrictedACL(), func(c *gin.Context) {
		c.Status(http.StatusOK)
	})
	if w := doGET(deny, "/overview"); w.Code != http.StatusForbidden {
		t.Fatalf("restricted want 403, got %d body=%s", w.Code, w.Body.String())
	}
}

func TestRequireServiceACL(t *testing.T) {
	bindings := []model.ClientAllowedJob{{ServiceID: "s1", JobCodes: nil}}
	r := gin.New()
	r.GET("/services/:serviceId", withAllowedJobs(bindings), RequireServiceACL(), func(c *gin.Context) {
		c.Status(http.StatusOK)
	})
	if w := doGET(r, "/services/s1"); w.Code != http.StatusOK {
		t.Fatalf("bound service want 200, got %d", w.Code)
	}
	if w := doGET(r, "/services/s2"); w.Code != http.StatusForbidden {
		t.Fatalf("unbound service want 403, got %d", w.Code)
	}
}

func TestRequireServiceWriteACL(t *testing.T) {
	bindings := []model.ClientAllowedJob{
		{ServiceID: "full", JobCodes: nil},
		{ServiceID: "limited", JobCodes: &[]string{"demo.*"}},
	}
	r := gin.New()
	r.POST("/services/:serviceId/credentials", withAllowedJobs(bindings), RequireServiceWriteACL(), func(c *gin.Context) {
		c.Status(http.StatusOK)
	})

	post := func(path string) int {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, path, nil)
		r.ServeHTTP(w, req)
		return w.Code
	}
	if code := post("/services/full/credentials"); code != http.StatusOK {
		t.Fatalf("full service write want 200, got %d", code)
	}
	if code := post("/services/limited/credentials"); code != http.StatusForbidden {
		t.Fatalf("limited job binding write want 403, got %d", code)
	}
	if code := post("/services/other/credentials"); code != http.StatusForbidden {
		t.Fatalf("unknown service write want 403, got %d", code)
	}
}
