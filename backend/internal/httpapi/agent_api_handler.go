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
	"resumepro/backend/internal/auth"
	"resumepro/backend/internal/files"
	"resumepro/backend/internal/resume"
	"resumepro/backend/internal/resumesvc"
	"resumepro/backend/internal/targetjob"
)

const agentPrincipalContextKey = "agent_principal"

type agentAPIHandler struct {
	keys       *agentkey.Service
	resumeRepo *resume.Repository
	resumeSvc  *resumesvc.Service
	targetSvc  *targetjob.Service
	storage    files.FileStorage
}

func newAgentAPIHandler(keys *agentkey.Service, resumeRepo *resume.Repository, resumeSvc *resumesvc.Service, targetSvc *targetjob.Service, storage files.FileStorage) *agentAPIHandler {
	return &agentAPIHandler{keys: keys, resumeRepo: resumeRepo, resumeSvc: resumeSvc, targetSvc: targetSvc, storage: storage}
}

type agentResumeInput struct {
	Title             string          `json:"title"`
	TemplateID        string          `json:"templateId"`
	Content           json.RawMessage `json:"content"`
	ExpectedUpdatedAt *time.Time      `json:"expectedUpdatedAt"`
	ChangeSummary     string          `json:"changeSummary"`
	SourceSummary     string          `json:"sourceSummary"`
}

type agentTargetJobInput struct {
	Company           string     `json:"company"`
	Position          string     `json:"position"`
	Requirements      string     `json:"requirements"`
	ExpectedUpdatedAt *time.Time `json:"expectedUpdatedAt"`
	ChangeSummary     string     `json:"changeSummary"`
	SourceSummary     string     `json:"sourceSummary"`
}

func (h *agentAPIHandler) workspace(context *gin.Context) {
	principal, ok := agentPrincipalFromContext(context)
	if !ok {
		writeAgentError(context, http.StatusUnauthorized, "authentication required", nil)
		return
	}
	if !h.keys.HasScope(principal, agentkey.ScopeResumeRead) && !h.keys.HasScope(principal, agentkey.ScopeTargetJobRead) {
		writeAgentError(context, http.StatusForbidden, "insufficient scope", nil)
		return
	}
	response := struct {
		Resumes    []resume.Resume       `json:"resumes"`
		TargetJobs []targetjob.TargetJob `json:"targetJobs"`
	}{Resumes: []resume.Resume{}, TargetJobs: []targetjob.TargetJob{}}
	if h.keys.HasScope(principal, agentkey.ScopeResumeRead) {
		if h.resumeRepo == nil {
			writeAgentError(context, http.StatusServiceUnavailable, "resume service unavailable", nil)
			return
		}
		items, err := h.resumeRepo.List(context.Request.Context(), principal.TenantID)
		if err != nil {
			writeAgentError(context, http.StatusInternalServerError, "could not list resumes", err)
			return
		}
		response.Resumes = items
	}
	if h.keys.HasScope(principal, agentkey.ScopeTargetJobRead) {
		if h.targetSvc == nil {
			writeAgentError(context, http.StatusServiceUnavailable, "target job service unavailable", nil)
			return
		}
		items, err := h.targetSvc.List(context.Request.Context(), principal.TenantID)
		if err != nil {
			writeAgentError(context, http.StatusInternalServerError, "could not list target jobs", err)
			return
		}
		if items == nil {
			items = []targetjob.TargetJob{}
		}
		response.TargetJobs = items
	}
	writeJSON(context, http.StatusOK, response)
}

func (h *agentAPIHandler) listResumes(context *gin.Context) {
	principal, ok := requireAgentScope(context, h.keys, agentkey.ScopeResumeRead)
	if !ok {
		return
	}
	items, err := h.resumeRepo.List(context.Request.Context(), principal.TenantID)
	if err != nil {
		writeAgentError(context, http.StatusInternalServerError, "could not list resumes", err)
		return
	}
	writeJSON(context, http.StatusOK, items)
}

func (h *agentAPIHandler) getResume(context *gin.Context) {
	principal, ok := requireAgentScope(context, h.keys, agentkey.ScopeResumeRead)
	if !ok {
		return
	}
	id, ok := agentRouteID(context, "resume")
	if !ok {
		return
	}
	item, err := h.resumeRepo.Get(context.Request.Context(), principal.TenantID, id)
	if err != nil {
		writeAgentResumeError(context, err)
		return
	}
	writeJSON(context, http.StatusOK, item)
}

func (h *agentAPIHandler) createResume(context *gin.Context) {
	principal, ok := requireAgentScope(context, h.keys, agentkey.ScopeResumeWrite)
	if !ok {
		return
	}
	if h.resumeSvc == nil {
		writeAgentError(context, http.StatusServiceUnavailable, "resume service unavailable", nil)
		return
	}
	input, ok := h.decodeAgentResumeInput(context, false)
	if !ok {
		return
	}
	if !validAvatarBinding(input.Content, agentAuthPrincipal(principal), h.storage) {
		writeAgentError(context, http.StatusBadRequest, "avatar URL and storage key must be a valid matching pair", nil)
		return
	}
	item, err := h.resumeSvc.Create(context.Request.Context(), resumesvc.CreateInput{
		Principal: agentAuthPrincipal(principal), Title: input.Title, TemplateID: input.TemplateID, Content: input.Content,
	})
	if err != nil {
		writeAgentResumeError(context, err)
		return
	}
	writeJSON(context, http.StatusCreated, item)
}

func (h *agentAPIHandler) updateResume(context *gin.Context) {
	principal, ok := requireAgentScope(context, h.keys, agentkey.ScopeResumeWrite)
	if !ok {
		return
	}
	id, ok := agentRouteID(context, "resume")
	if !ok {
		return
	}
	input, ok := h.decodeAgentResumeInput(context, true)
	if !ok {
		return
	}
	current, err := h.resumeRepo.Get(context.Request.Context(), principal.TenantID, id)
	if err != nil {
		writeAgentResumeError(context, err)
		return
	}
	if avatarStorageKeyForAgent(input.Content) != avatarStorageKeyForAgent(json.RawMessage(current.Content)) {
		writeAgentError(context, http.StatusUnprocessableEntity, "avatarStorageKey cannot be modified by an agent", nil)
		return
	}
	if !validAvatarBinding(input.Content, agentAuthPrincipal(principal), h.storage) {
		writeAgentError(context, http.StatusBadRequest, "avatar URL and storage key must be a valid matching pair", nil)
		return
	}
	item, err := h.resumeSvc.Update(context.Request.Context(), principal.TenantID, id, resumesvc.UpdateInput{
		Principal: agentAuthPrincipal(principal), Title: input.Title, TemplateID: input.TemplateID, Content: input.Content, ExpectedUpdatedAt: input.ExpectedUpdatedAt,
	})
	if err != nil {
		writeAgentResumeError(context, err)
		return
	}
	writeJSON(context, http.StatusOK, item)
}

func (h *agentAPIHandler) listTargetJobs(context *gin.Context) {
	principal, ok := requireAgentScope(context, h.keys, agentkey.ScopeTargetJobRead)
	if !ok {
		return
	}
	if h.targetSvc == nil {
		writeAgentError(context, http.StatusServiceUnavailable, "target job service unavailable", nil)
		return
	}
	items, err := h.targetSvc.List(context.Request.Context(), principal.TenantID)
	if err != nil {
		writeAgentError(context, http.StatusInternalServerError, "could not list target jobs", err)
		return
	}
	if items == nil {
		items = []targetjob.TargetJob{}
	}
	writeJSON(context, http.StatusOK, items)
}

func (h *agentAPIHandler) createTargetJob(context *gin.Context) {
	principal, ok := requireAgentScope(context, h.keys, agentkey.ScopeTargetJobWrite)
	if !ok {
		return
	}
	if h.targetSvc == nil {
		writeAgentError(context, http.StatusServiceUnavailable, "target job service unavailable", nil)
		return
	}
	input, ok := decodeAgentTargetJobInput(context, false)
	if !ok {
		return
	}
	item, err := h.targetSvc.Create(context.Request.Context(), principal.TenantID, targetjob.CreateInput{
		Company: input.Company, Position: input.Position, Requirements: input.Requirements,
	})
	if err != nil {
		writeAgentTargetJobError(context, err)
		return
	}
	writeJSON(context, http.StatusCreated, item)
}

func (h *agentAPIHandler) updateTargetJob(context *gin.Context) {
	principal, ok := requireAgentScope(context, h.keys, agentkey.ScopeTargetJobWrite)
	if !ok {
		return
	}
	id, ok := agentRouteID(context, "target job")
	if !ok {
		return
	}
	input, ok := decodeAgentTargetJobInput(context, true)
	if !ok {
		return
	}
	item, err := h.targetSvc.Update(context.Request.Context(), principal.TenantID, id, targetjob.UpdateInput{
		Company: input.Company, Position: input.Position, Requirements: input.Requirements, ExpectedUpdatedAt: input.ExpectedUpdatedAt,
	})
	if err != nil {
		writeAgentTargetJobError(context, err)
		return
	}
	writeJSON(context, http.StatusOK, item)
}

func requireAgentScope(context *gin.Context, service *agentkey.Service, scope string) (agentkey.APIKey, bool) {
	principal, ok := agentPrincipalFromContext(context)
	if !ok {
		writeAgentError(context, http.StatusUnauthorized, "authentication required", nil)
		return agentkey.APIKey{}, false
	}
	if !service.HasScope(principal, scope) {
		writeAgentError(context, http.StatusForbidden, "insufficient scope", nil)
		return agentkey.APIKey{}, false
	}
	return principal, true
}

func agentAuthPrincipal(principal agentkey.APIKey) auth.Principal {
	return auth.Principal{UserID: principal.UserID, TenantID: principal.TenantID}
}

func agentPrincipalFromContext(context *gin.Context) (agentkey.APIKey, bool) {
	value, ok := context.Get(agentPrincipalContextKey)
	if !ok {
		return agentkey.APIKey{}, false
	}
	principal, ok := value.(agentkey.APIKey)
	return principal, ok
}

func agentRouteID(context *gin.Context, resource string) (int64, bool) {
	id, err := strconv.ParseInt(context.Param("id"), 10, 64)
	if err != nil || id < 1 {
		writeAgentError(context, http.StatusNotFound, resource+" not found", nil)
		return 0, false
	}
	return id, true
}

func (h *agentAPIHandler) decodeAgentResumeInput(context *gin.Context, update bool) (agentResumeInput, bool) {
	var input agentResumeInput
	if !decodeAgentJSON(context, &input) {
		return agentResumeInput{}, false
	}
	if update && input.ExpectedUpdatedAt == nil {
		writeAgentError(context, http.StatusBadRequest, "expectedUpdatedAt is required", nil)
		return agentResumeInput{}, false
	}
	if strings.TrimSpace(input.Title) == "" || strings.TrimSpace(input.TemplateID) == "" || !validString(input.Title) || !validTemplateID(input.TemplateID) || !validAgentSummaries(input.ChangeSummary, input.SourceSummary) || !validResumeContent(input.Content, input.Title, input.TemplateID) {
		writeAgentError(context, http.StatusBadRequest, "invalid resume input", nil)
		return agentResumeInput{}, false
	}
	if containsAgentSensitiveContent(input.Title) || containsAgentSensitiveContent(input.ChangeSummary) || containsAgentSensitiveContent(input.SourceSummary) || containsAgentSensitiveResumeContent(input.Content) {
		writeAgentError(context, http.StatusUnprocessableEntity, "content contains sensitive credentials", nil)
		return agentResumeInput{}, false
	}
	return input, true
}

func decodeAgentTargetJobInput(context *gin.Context, update bool) (agentTargetJobInput, bool) {
	var input agentTargetJobInput
	if !decodeAgentJSON(context, &input) {
		return agentTargetJobInput{}, false
	}
	if update && input.ExpectedUpdatedAt == nil || !validAgentSummaries(input.ChangeSummary, input.SourceSummary) {
		writeAgentError(context, http.StatusBadRequest, "invalid target job input", nil)
		return agentTargetJobInput{}, false
	}
	if containsAgentSensitiveContent(input.Company) || containsAgentSensitiveContent(input.Position) || containsAgentSensitiveContent(input.Requirements) || containsAgentSensitiveContent(input.ChangeSummary) || containsAgentSensitiveContent(input.SourceSummary) {
		writeAgentError(context, http.StatusUnprocessableEntity, "content contains sensitive credentials", nil)
		return agentTargetJobInput{}, false
	}
	return input, true
}

func decodeAgentJSON(context *gin.Context, destination any) bool {
	context.Request.Body = http.MaxBytesReader(context.Writer, context.Request.Body, maxResumeRequestBodyBytes)
	decoder := json.NewDecoder(context.Request.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(destination); err != nil || decoder.Decode(&struct{}{}) != io.EOF {
		writeAgentError(context, http.StatusBadRequest, "invalid JSON request body", nil)
		return false
	}
	return true
}

func validAgentSummaries(changeSummary, sourceSummary string) bool {
	return strings.TrimSpace(changeSummary) != "" && strings.TrimSpace(sourceSummary) != "" && len(changeSummary) <= 2000 && len(sourceSummary) <= 2000
}

func avatarStorageKeyForAgent(content json.RawMessage) string {
	var document struct {
		Profile struct {
			AvatarStorageKey string `json:"avatarStorageKey"`
		} `json:"profile"`
	}
	if json.Unmarshal(content, &document) != nil {
		return ""
	}
	return document.Profile.AvatarStorageKey
}

func writeAgentResumeError(context *gin.Context, err error) {
	switch {
	case err == nil:
		return
	case errors.Is(err, resume.ErrNotFound):
		writeAgentError(context, http.StatusNotFound, "resume not found", nil)
	case errors.Is(err, resume.ErrConflict):
		writeAgentError(context, http.StatusConflict, "resume update conflict", nil)
	case errors.Is(err, resume.ErrAvatarKeyInUse), errors.Is(err, resume.ErrAvatarKeyReserved):
		writeAgentError(context, http.StatusConflict, "avatar image is already used by another resume", nil)
	case errors.Is(err, resume.ErrTargetJobNotFound), strings.Contains(err.Error(), "target job"):
		writeAgentError(context, http.StatusBadRequest, "target job not found or not owned by tenant", nil)
	case errors.Is(err, resumesvc.ErrAvatarRetention):
		writeAgentError(context, http.StatusInternalServerError, "could not retain avatar image", err)
	default:
		writeAgentError(context, http.StatusInternalServerError, "resume operation failed", err)
	}
}

func writeAgentTargetJobError(context *gin.Context, err error) {
	switch {
	case err == nil:
		return
	case errors.Is(err, targetjob.ErrNotFound):
		writeAgentError(context, http.StatusNotFound, "target job not found", nil)
	case errors.Is(err, targetjob.ErrConflict):
		writeAgentError(context, http.StatusConflict, "target job update conflict", nil)
	case errors.Is(err, targetjob.ErrValidation):
		writeAgentError(context, http.StatusBadRequest, err.Error(), nil)
	default:
		writeAgentError(context, http.StatusInternalServerError, "target job operation failed", err)
	}
}

func writeAgentError(context *gin.Context, status int, message string, err error) {
	if status >= http.StatusInternalServerError && err != nil {
		context.Set(serverErrorContextKey, err)
	}
	writeError(context, status, message)
}
