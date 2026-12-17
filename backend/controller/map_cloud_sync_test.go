package controller

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestMapCloudSyncEndpointsRequireAdmin(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for name, handler := range map[string]gin.HandlerFunc{
		"config":  GetMapCloudSyncConfig,
		"status":  GetMapCloudSyncStatus,
		"preview": PreviewMapCloudSync,
		"test":    TestMapCloudSyncConnection,
	} {
		t.Run(name, func(t *testing.T) {
			router := gin.New()
			router.GET("/", func(c *gin.Context) { c.Set("role", "guest"); handler(c) })
			response := httptest.NewRecorder()
			router.ServeHTTP(response, httptest.NewRequest("GET", "/", nil))
			if response.Code != 403 || !strings.Contains(response.Body.String(), "需要管理员权限") {
				t.Fatalf("status=%d body=%q", response.Code, response.Body.String())
			}
		})
	}
}
