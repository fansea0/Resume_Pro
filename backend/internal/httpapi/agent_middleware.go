package httpapi

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"resumepro/backend/internal/agentkey"
)

func requireAgentAuthentication(service *agentkey.Service) gin.HandlerFunc {
	return func(context *gin.Context) {
		parts := strings.Fields(context.GetHeader("Authorization"))
		if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
			writeAgentError(context, http.StatusUnauthorized, "authentication required", nil)
			context.Abort()
			return
		}
		item, err := service.Authenticate(context.Request.Context(), parts[1])
		if err != nil {
			if errors.Is(err, agentkey.ErrInvalidCredentials) {
				if item.ID > 0 {
					keyID := item.ID
					service.Audit(context.Request.Context(), agentkey.AuditInput{
						TenantID: item.TenantID, UserID: item.UserID, APIKeyID: &keyID,
						Action: "authenticate", ResourceType: "agent_key", Result: agentkey.ResultRejected,
						RequestID: requestIDFrom(context), Metadata: map[string]any{"reason": "invalid_credentials"},
					})
				}
				writeAgentError(context, http.StatusUnauthorized, "authentication required", nil)
				context.Abort()
				return
			}
			writeAgentError(context, http.StatusInternalServerError, "agent authentication failed", err)
			context.Abort()
			return
		}
		context.Set(agentPrincipalContextKey, item)
	}
}

func agentRequestMiddleware(service *agentkey.Service) gin.HandlerFunc {
	return func(context *gin.Context) {
		principal, ok := agentPrincipalFromContext(context)
		if !ok {
			context.Next()
			return
		}
		action, resourceType, resourceID, metadata := agentAuditContext(context)
		keyID := principal.ID
		defer func() {
			status := context.Writer.Status()
			result := agentkey.ResultSuccess
			if status >= http.StatusInternalServerError {
				result = agentkey.ResultFailed
			} else if status >= http.StatusBadRequest {
				result = agentkey.ResultRejected
			}
			service.Audit(context.Request.Context(), agentkey.AuditInput{
				TenantID: principal.TenantID, UserID: principal.UserID, APIKeyID: &keyID,
				Action: action, ResourceType: resourceType, ResourceID: resourceID, Result: result,
				RequestID: requestIDFrom(context), Metadata: metadata,
			})
		}()

		if context.Request.Method != http.MethodPost && context.Request.Method != http.MethodPut {
			context.Next()
			return
		}
		idempotencyKey := strings.TrimSpace(context.GetHeader("Idempotency-Key"))
		if idempotencyKey == "" || len(idempotencyKey) > 128 {
			writeAgentError(context, http.StatusBadRequest, "Idempotency-Key header is required", nil)
			context.Abort()
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(context.Writer, context.Request.Body, maxResumeRequestBodyBytes))
		if err != nil {
			writeAgentError(context, http.StatusBadRequest, "invalid request body", nil)
			context.Abort()
			return
		}
		context.Request.Body = io.NopCloser(bytes.NewReader(body))
		metadata = agentWriteMetadata(body, metadata)
		hash := sha256.Sum256([]byte(context.Request.Method + "\n" + context.Request.URL.Path + "\n" + string(body)))
		requestHash := hex.EncodeToString(hash[:])

		originalWriter := context.Writer
		capture := &agentCaptureWriter{ResponseWriter: originalWriter}
		context.Writer = capture
		result, err := service.RunIdempotent(context.Request.Context(), principal, idempotencyKey, context.Request.Method, context.Request.URL.Path, requestHash, func() (int, string) {
			context.Next()
			status := capture.status
			if status == 0 {
				status = http.StatusOK
			}
			return status, capture.body.String()
		})
		context.Writer = originalWriter
		if err != nil {
			if errors.Is(err, agentkey.ErrIdempotencyConflict) || errors.Is(err, agentkey.ErrIdempotencyInProgress) {
				writeAgentError(context, http.StatusConflict, "idempotency key conflict", nil)
			} else {
				writeAgentError(context, http.StatusInternalServerError, "could not process idempotent request", err)
			}
			context.Abort()
			return
		}
		context.Header("Content-Type", "application/json")
		if result.Replay {
			context.Header("Idempotency-Replayed", "true")
		}
		context.Status(result.Status)
		_, _ = context.Writer.Write([]byte(result.Body))
		context.Abort()
	}
}

type agentCaptureWriter struct {
	gin.ResponseWriter
	body   bytes.Buffer
	status int
}

func (w *agentCaptureWriter) WriteHeader(status int) {
	if w.status != 0 {
		return
	}
	w.status = status
}

func (w *agentCaptureWriter) Write(data []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.body.Write(data)
}

func (w *agentCaptureWriter) Written() bool { return w.status != 0 }

func agentAuditContext(context *gin.Context) (action, resourceType string, resourceID *int64, metadata map[string]any) {
	metadata = map[string]any{}
	path := context.Request.URL.Path
	method := strings.ToLower(context.Request.Method)
	switch {
	case strings.Contains(path, "/workspace"):
		return "workspace.read", "workspace", nil, metadata
	case strings.Contains(path, "/target-jobs"):
		resourceType = "target_job"
		if id, err := strconv.ParseInt(context.Param("id"), 10, 64); err == nil && id > 0 {
			resourceID = &id
		}
	case strings.Contains(path, "/resumes"):
		resourceType = "resume"
		if id, err := strconv.ParseInt(context.Param("id"), 10, 64); err == nil && id > 0 {
			resourceID = &id
		}
	default:
		resourceType = "agent"
	}
	operation := "list"
	if resourceID != nil {
		operation = "get"
	}
	if method == "post" {
		operation = "create"
	} else if method == "put" {
		operation = "update"
	}
	return resourceType + "." + operation, resourceType, resourceID, metadata
}

func agentWriteMetadata(body []byte, metadata map[string]any) map[string]any {
	var input struct {
		ChangeSummary string `json:"changeSummary"`
		SourceSummary string `json:"sourceSummary"`
	}
	if json.Unmarshal(body, &input) == nil {
		if containsAgentSensitiveContent(input.ChangeSummary) || containsAgentSensitiveContent(input.SourceSummary) {
			return metadata
		}
		metadata["changeSummary"] = agentSummary(input.ChangeSummary)
		metadata["sourceSummary"] = agentSummary(input.SourceSummary)
	}
	return metadata
}
