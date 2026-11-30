package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"resumepro/backend/internal/agentkey"
)

type agentKeyHandler struct {
	service *agentkey.Service
}

func newAgentKeyHandler(service *agentkey.Service) *agentKeyHandler {
	return &agentKeyHandler{service: service}
}

type createAgentKeyInput struct {
	Name      string   `json:"name"`
	Scopes    []string `json:"scopes"`
	ExpiresAt *string  `json:"expiresAt"`
}

type createdAgentKeyResponse struct {
	agentkey.APIKey
	Secret string `json:"secret"`
}

func (h *agentKeyHandler) create(context *gin.Context) {
	principal, ok := principalFromContext(context)
	if !ok {
		writeError(context, http.StatusUnauthorized, "authentication required")
		return
	}
	input, ok := decodeAgentKeyInput(context)
	if !ok {
		return
	}
	var expiresAt *time.Time
	if input.ExpiresAt != nil {
		parsed, err := time.Parse(time.RFC3339, *input.ExpiresAt)
		if err != nil {
			writeError(context, http.StatusBadRequest, "expiresAt must be an RFC3339 timestamp")
			return
		}
		expiresAt = &parsed
	}
	created, err := h.service.Create(context.Request.Context(), agentkey.CreateKeyInput{
		TenantID: principal.TenantID, UserID: principal.UserID, Name: input.Name, Scopes: input.Scopes, ExpiresAt: expiresAt,
	})
	if err != nil {
		if errors.Is(err, agentkey.ErrValidation) || errors.Is(err, agentkey.ErrMissingScope) || errors.Is(err, agentkey.ErrUnknownScope) || errors.Is(err, agentkey.ErrInvalidExpiresAt) {
			writeError(context, http.StatusBadRequest, err.Error())
			return
		}
		writeAgentError(context, http.StatusInternalServerError, "could not create agent api key", err)
		return
	}
	keyID := created.Key.ID
	h.service.Audit(context.Request.Context(), agentkey.AuditInput{
		TenantID: principal.TenantID, UserID: principal.UserID, APIKeyID: &keyID,
		Action: "agent_key.create", ResourceType: "agent_key", ResourceID: &keyID, Result: agentkey.ResultSuccess,
		RequestID: requestIDFrom(context),
		Metadata:  map[string]any{"name": created.Key.Name, "prefix": created.Key.Prefix, "scopes": created.Key.Scopes},
	})
	context.Header("Cache-Control", "no-store")
	writeJSON(context, http.StatusCreated, createdAgentKeyResponse{APIKey: created.Key, Secret: created.Secret})
}

func (h *agentKeyHandler) list(context *gin.Context) {
	principal, ok := principalFromContext(context)
	if !ok {
		writeError(context, http.StatusUnauthorized, "authentication required")
		return
	}
	items, err := h.service.List(context.Request.Context(), principal.TenantID, principal.UserID)
	if err != nil {
		writeAgentError(context, http.StatusInternalServerError, "could not list agent api keys", err)
		return
	}
	context.Header("Cache-Control", "no-store")
	writeJSON(context, http.StatusOK, items)
}

func (h *agentKeyHandler) revoke(context *gin.Context) {
	principal, ok := principalFromContext(context)
	if !ok {
		writeError(context, http.StatusUnauthorized, "authentication required")
		return
	}
	id, err := strconv.ParseInt(context.Param("id"), 10, 64)
	if err != nil || id < 1 {
		writeError(context, http.StatusNotFound, "agent api key not found")
		return
	}
	if err := h.service.Revoke(context.Request.Context(), principal.TenantID, principal.UserID, id); err != nil {
		if errors.Is(err, agentkey.ErrNotFound) {
			writeError(context, http.StatusNotFound, "agent api key not found")
			return
		}
		writeAgentError(context, http.StatusInternalServerError, "could not revoke agent api key", err)
		return
	}
	h.service.Audit(context.Request.Context(), agentkey.AuditInput{
		TenantID: principal.TenantID, UserID: principal.UserID, APIKeyID: &id,
		Action: "agent_key.revoke", ResourceType: "agent_key", ResourceID: &id, Result: agentkey.ResultSuccess,
		RequestID: requestIDFrom(context), Metadata: map[string]any{},
	})
	context.Status(http.StatusNoContent)
}

func (h *agentKeyHandler) audit(context *gin.Context) {
	principal, ok := principalFromContext(context)
	if !ok {
		writeError(context, http.StatusUnauthorized, "authentication required")
		return
	}
	limit, err := strconv.Atoi(context.DefaultQuery("limit", "50"))
	if err != nil || limit < 1 {
		writeError(context, http.StatusBadRequest, "limit must be a positive integer")
		return
	}
	if limit > 200 {
		limit = 200
	}
	items, err := h.service.ListAudit(context.Request.Context(), principal.TenantID, limit)
	if err != nil {
		writeAgentError(context, http.StatusInternalServerError, "could not list agent audit logs", err)
		return
	}
	writeJSON(context, http.StatusOK, map[string]any{"items": items})
}

func decodeAgentKeyInput(context *gin.Context) (createAgentKeyInput, bool) {
	context.Request.Body = http.MaxBytesReader(context.Writer, context.Request.Body, 16<<10)
	decoder := json.NewDecoder(context.Request.Body)
	decoder.DisallowUnknownFields()
	var input createAgentKeyInput
	if err := decoder.Decode(&input); err != nil || decoder.Decode(&struct{}{}) != io.EOF {
		writeError(context, http.StatusBadRequest, "name and scopes are required")
		return createAgentKeyInput{}, false
	}
	return input, true
}

func agentSummary(value string) string {
	value = strings.TrimSpace(value)
	if len(value) > 2000 {
		return value[:2000]
	}
	return value
}
