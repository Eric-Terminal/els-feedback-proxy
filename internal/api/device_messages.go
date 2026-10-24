package api

import (
	"errors"
	"html/template"
	"net/http"
	"strings"
	"time"

	"els-feedback-proxy/internal/store"
	"github.com/gin-gonic/gin"
)

var deviceMessageTemplate = template.Must(template.ParseFS(announcementAdminWeb, "web/device-messages.html"))

func (s *Server) registerDeviceMessageRoutes() {
	if s.deviceMessages == nil {
		return
	}
	group := s.engine.Group("/v1/device-messages")
	group.Use(func(c *gin.Context) {
		// 私密接口独立于可缓存公告；包括错误响应也禁止浏览器和 CDN 缓存。
		c.Header("Cache-Control", "private, no-store")
		c.Header("Cloudflare-CDN-Cache-Control", "no-store")
		c.Header("Vary", "Authorization")
		if !s.telemetryLimiter.Allow("device-messages:"+c.ClientIP(), 60, time.Minute) {
			writeError(c, http.StatusTooManyRequests, "请求过于频繁")
			c.Abort()
			return
		}
		header := c.GetHeader("Authorization")
		if !strings.HasPrefix(header, "Bearer ") {
			writeError(c, http.StatusUnauthorized, "设备凭据无效")
			c.Abort()
			return
		}
		deviceID, valid := store.DeviceIDForToken(strings.TrimPrefix(header, "Bearer "))
		if !valid || c.GetHeader("X-ELS-Device-ID") != deviceID {
			writeError(c, http.StatusUnauthorized, "设备凭据无效")
			c.Abort()
			return
		}
		c.Set("deviceID", deviceID)
	})
	group.GET("", func(c *gin.Context) { c.JSON(http.StatusOK, s.deviceMessages.Pending(c.GetString("deviceID"))) })
	group.POST("/:key/responses", func(c *gin.Context) {
		var input store.DeviceMessageResponse
		if err := decodeSurveyJSON(c, &input); err != nil {
			writeError(c, http.StatusBadRequest, "回答格式无效")
			return
		}
		if err := s.deviceMessages.Respond(c.GetString("deviceID"), c.Param("key"), input); err != nil {
			writeDeviceMessageError(c, err)
			return
		}
		c.JSON(http.StatusOK, gin.H{"success": true})
	})
}

func (s *Server) registerDeviceMessageAdminRoutes() {
	group := s.adminEngine.Group("/v1/admin/device-messages")
	group.Use(s.requireAdmin)
	group.Use(func(c *gin.Context) { c.Header("Cache-Control", "no-store") })
	group.GET("", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"records": s.deviceMessages.List(strings.TrimSpace(c.Query("device_id")))})
	})
	group.POST("", func(c *gin.Context) {
		var input store.DeviceMessageInput
		if err := decodeSurveyJSON(c, &input); err != nil {
			writeError(c, http.StatusBadRequest, err.Error())
			return
		}
		record, err := s.deviceMessages.Create(input)
		if err != nil {
			writeDeviceMessageError(c, err)
			return
		}
		c.JSON(http.StatusCreated, gin.H{"record": record})
	})
	group.POST("/:key/close", func(c *gin.Context) {
		if err := s.deviceMessages.Close(c.Param("key")); err != nil {
			writeDeviceMessageError(c, err)
			return
		}
		c.Status(http.StatusNoContent)
	})
	group.DELETE("/:key", func(c *gin.Context) {
		if err := s.deviceMessages.Delete(c.Param("key")); err != nil {
			writeDeviceMessageError(c, err)
			return
		}
		c.Status(http.StatusNoContent)
	})
}

func writeDeviceMessageError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, store.ErrDeviceMessageNotFound):
		writeError(c, http.StatusNotFound, err.Error())
	case errors.Is(err, store.ErrDeviceMessageClosed):
		writeError(c, http.StatusGone, err.Error())
	default:
		writeError(c, http.StatusBadRequest, err.Error())
	}
}

func (s *Server) handleDeviceMessageAdminPage(c *gin.Context) {
	writeAnnouncementAdminPageHeaders(c)
	if !s.prepareAdminPageSession(c) {
		return
	}
	if err := deviceMessageTemplate.ExecuteTemplate(c.Writer, "device-messages.html", s.adminPageData()); err != nil {
		c.Status(http.StatusInternalServerError)
	}
}
