package middlewares

import (
	"net/http"
	"os"
	"strings"

	"github.com/gin-gonic/gin"
)

// ServiceAPIAuth accepts the former service token and the manager password.
// It deliberately does not accept map-upload-only credentials because these
// endpoints can delete maps, change server state, and execute RCON commands.
func ServiceAPIAuth() gin.HandlerFunc {
	return func(c *gin.Context) {
		credential := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(c.GetHeader("Authorization")), "Bearer "))
		if credential == "" {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"detail": "missing bearer token"})
			return
		}
		serviceToken := strings.TrimSpace(os.Getenv("L4D2_SERVICE_TOKEN"))
		managerPassword := strings.TrimSpace(os.Getenv("L4D2_MANAGER_PASSWORD"))
		if (serviceToken == "" || credential != serviceToken) && (managerPassword == "" || credential != managerPassword) {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"detail": "invalid bearer token"})
			return
		}
		c.Set("role", RoleAdmin)
		c.Next()
	}
}
