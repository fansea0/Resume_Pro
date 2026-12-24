package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"resumepro/backend/internal/mail"
)

const mailBadFieldsCode = 40003

type mailHandler struct{ service *mail.Service }

type mailResponse struct {
	Code      int    `json:"code"`
	Msg       string `json:"msg"`
	Data      any    `json:"data"`
	RequestID string `json:"request_id,omitempty"`
}

// 仅在邮件路由转换旧信封，仍由 writeError 维护认证错误、请求 ID 和 5xx 日志上下文。
type mailErrorWriter struct {
	gin.ResponseWriter
	code int
}

func (w *mailErrorWriter) Write(p []byte) (int, error) {
	if w.Status() < 400 {
		return w.ResponseWriter.Write(p)
	}
	var legacy struct {
		Error     string `json:"error"`
		RequestID string `json:"request_id"`
	}
	if err := json.Unmarshal(p, &legacy); err != nil {
		return 0, err
	}
	body, err := json.Marshal(mailResponse{Code: w.code, Msg: legacy.Error, RequestID: legacy.RequestID})
	if err != nil {
		return 0, err
	}
	if _, err := w.ResponseWriter.Write(append(body, '\n')); err != nil {
		return 0, err
	}
	return len(p), nil
}

func mailErrorEnvelope(c *gin.Context) {
	c.Writer = &mailErrorWriter{ResponseWriter: c.Writer, code: 40101}
	noStore(c)
	c.Next()
}

func writeMailError(c *gin.Context, status, code int, msg string, err error) {
	c.Writer.(*mailErrorWriter).code = code
	writeError(c, status, msg, err)
}

func (h mailHandler) listTemplates(c *gin.Context) {
	tenantID, ok := h.tenant(c)
	if !ok {
		return
	}
	items, err := h.service.ListTemplates(c.Request.Context(), tenantID)
	if err != nil {
		handleMailError(c, err)
		return
	}
	writeJSON(c, http.StatusOK, mailResponse{Msg: "ok", Data: items})
}

func (h mailHandler) saveTemplate(c *gin.Context) {
	tenantID, ok := h.tenant(c)
	if !ok {
		return
	}
	resumeID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	var in struct {
		Name      string `json:"name"`
		Subject   string `json:"subject"`
		Intro     string `json:"intro"`
		Signature string `json:"signature"`
	}
	if err != nil || resumeID < 1 || !decodeMailJSON(c, &in) {
		handleMailError(c, mail.ErrInvalidFields)
		return
	}
	saved, err := h.service.SaveTemplate(c.Request.Context(), tenantID, mail.Template{ResumeID: resumeID, Name: in.Name, Subject: in.Subject, Intro: in.Intro, Signature: in.Signature})
	if err != nil {
		handleMailError(c, err)
		return
	}
	writeJSON(c, http.StatusOK, mailResponse{Msg: "ok", Data: saved})
}

func (h mailHandler) deleteTemplate(c *gin.Context) {
	tenantID, ok := h.tenant(c)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id < 1 {
		handleMailError(c, mail.ErrInvalidFields)
		return
	}
	if err = h.service.DeleteTemplate(c.Request.Context(), tenantID, id); err != nil {
		if errors.Is(err, mail.ErrNotFound) {
			writeMailError(c, http.StatusNotFound, 40402, "邮件模板不存在", nil)
			return
		}
		handleMailError(c, err)
		return
	}
	writeJSON(c, http.StatusOK, mailResponse{Msg: "ok"})
}

func (h mailHandler) getSettings(c *gin.Context) {
	tenantID, ok := h.tenant(c)
	if !ok {
		return
	}
	settings, err := h.service.GetSettings(c.Request.Context(), tenantID)
	if err != nil {
		handleMailError(c, err)
		return
	}
	writeJSON(c, http.StatusOK, mailResponse{Msg: "ok", Data: mailSettingsResponse(settings)})
}

type mailSettings struct {
	SenderEmail      string `json:"senderEmail"`
	SenderVerified   bool   `json:"senderVerified"`
	DefaultSubject   string `json:"defaultSubject"`
	DefaultIntro     string `json:"defaultIntro"`
	DefaultSignature string `json:"defaultSignature"`
}

func mailSettingsResponse(settings *mail.DeliverySettings) mailSettings {
	return mailSettings{SenderEmail: settings.Email, SenderVerified: settings.VerifiedAt != nil,
		DefaultSubject: settings.DefaultSubject, DefaultIntro: settings.DefaultIntro, DefaultSignature: settings.DefaultSignature}
}

func (h mailHandler) saveSettings(c *gin.Context) {
	tenantID, ok := h.tenant(c)
	if !ok {
		return
	}
	var in struct {
		SenderEmail      string `json:"senderEmail"`
		DefaultSubject   string `json:"defaultSubject"`
		DefaultIntro     string `json:"defaultIntro"`
		DefaultSignature string `json:"defaultSignature"`
	}
	if !decodeMailJSON(c, &in) {
		handleMailError(c, mail.ErrInvalidFields)
		return
	}
	settings, err := h.service.SaveSettings(c.Request.Context(), tenantID, mail.DeliverySettings{
		Email: in.SenderEmail, DefaultSubject: in.DefaultSubject, DefaultIntro: in.DefaultIntro, DefaultSignature: in.DefaultSignature,
	})
	if err != nil {
		handleMailError(c, err)
		return
	}
	writeJSON(c, http.StatusOK, mailResponse{Msg: "ok", Data: mailSettingsResponse(settings)})
}

func (h mailHandler) sendVerification(c *gin.Context) {
	tenantID, ok := h.tenant(c)
	if !ok {
		return
	}
	if err := h.service.SendVerificationCode(c.Request.Context(), tenantID); err != nil {
		handleMailError(c, err)
		return
	}
	writeJSON(c, http.StatusOK, mailResponse{Msg: "verification code sent", Data: map[string]int{
		"expiresIn": int(mail.VerificationTTL.Seconds()), "retryAfter": int(mail.VerificationResendInterval.Seconds()),
	}})
}

func (h mailHandler) confirmVerification(c *gin.Context) {
	tenantID, ok := h.tenant(c)
	if !ok {
		return
	}
	var in struct {
		Code string `json:"code"`
	}
	if !decodeMailJSON(c, &in) {
		handleMailError(c, mail.ErrVerificationInvalid)
		return
	}
	settings, err := h.service.ConfirmVerificationCode(c.Request.Context(), tenantID, in.Code)
	if err != nil {
		handleMailError(c, err)
		return
	}
	writeJSON(c, http.StatusOK, mailResponse{Msg: "email verified", Data: struct {
		SenderEmail    string `json:"senderEmail"`
		SenderVerified bool   `json:"senderVerified"`
	}{settings.Email, true}})
}

func (h mailHandler) sendResumeEmail(c *gin.Context) {
	tenantID, ok := h.tenant(c)
	if !ok {
		return
	}
	resumeID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || resumeID < 1 {
		handleMailError(c, mail.ErrNotFound)
		return
	}
	in, err := decodeResumeEmail(c)
	if err != nil {
		handleMailError(c, err)
		return
	}
	in.ResumeID = resumeID
	delivery, err := h.service.SendResumeEmail(c.Request.Context(), tenantID, in)
	if err != nil {
		handleMailError(c, err)
		return
	}
	msg := "resume email sent"
	if delivery.Status == mail.StatusPending {
		msg = "resume email pending"
	}
	writeJSON(c, http.StatusOK, mailResponse{Msg: msg, Data: struct {
		DeliveryID     int64  `json:"deliveryId"`
		Status         string `json:"status"`
		AttachmentName string `json:"attachmentName"`
	}{delivery.ID, delivery.Status, delivery.AttachmentName}})
}

func (h mailHandler) tenant(c *gin.Context) (int64, bool) {
	principal, ok := principalFromContext(c)
	if !ok {
		writeMailError(c, http.StatusUnauthorized, 40101, "authentication required", nil)
		return 0, false
	}
	if h.service == nil {
		handleMailError(c, mail.ErrUnavailable)
		return 0, false
	}
	return principal.TenantID, true
}

func decodeMailJSON(c *gin.Context, value any) bool {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 64<<10)
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()
	return decoder.Decode(value) == nil && decoder.Decode(&struct{}{}) == io.EOF
}

func decodeResumeEmail(c *gin.Context) (mail.ResumeEmailInput, error) {
	const maxPartText = 16 << 10
	contentTypes := c.Request.Header.Values("Content-Type")
	if len(contentTypes) != 1 {
		return mail.ResumeEmailInput{}, mail.ErrInvalidFields
	}
	mediaType, _, err := mime.ParseMediaType(contentTypes[0])
	if err != nil || mediaType != "multipart/form-data" {
		return mail.ResumeEmailInput{}, mail.ErrInvalidFields
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, mail.MaxPDFBytes+(128<<10))
	reader, err := c.Request.MultipartReader()
	if err != nil {
		return mail.ResumeEmailInput{}, mail.ErrInvalidFields
	}
	var in mail.ResumeEmailInput
	fields := map[string]*string{
		"recipientEmail": &in.RecipientEmail, "subject": &in.Subject, "intro": &in.Intro,
		"signature": &in.Signature, "idempotencyKey": &in.IdempotencyKey,
	}
	// 不用 ParseMultipartForm，避免大 PDF 落盘；每个 part 都单独限制读取长度。
	for {
		part, err := reader.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return mail.ResumeEmailInput{}, mail.ErrInvalidFields
		}
		name := part.FormName()
		if name == "pdf" {
			if in.PDF != nil || part.FileName() == "" {
				return mail.ResumeEmailInput{}, mail.ErrInvalidPDF
			}
			mediaType, _, err := mime.ParseMediaType(part.Header.Get("Content-Type"))
			if err != nil || mediaType != "application/pdf" {
				return mail.ResumeEmailInput{}, mail.ErrInvalidPDF
			}
			pdf, err := io.ReadAll(io.LimitReader(part, mail.MaxPDFBytes+1))
			if err != nil || len(pdf) == 0 || len(pdf) > mail.MaxPDFBytes {
				return mail.ResumeEmailInput{}, mail.ErrInvalidPDF
			}
			in.PDF, in.AttachmentName, in.AttachmentContentType = pdf, part.FileName(), mediaType
			continue
		}
		dest, ok := fields[name]
		if !ok || part.FileName() != "" {
			return mail.ResumeEmailInput{}, mail.ErrInvalidFields
		}
		content, err := io.ReadAll(io.LimitReader(part, maxPartText+1))
		if err != nil || len(content) > maxPartText {
			return mail.ResumeEmailInput{}, mail.ErrInvalidFields
		}
		*dest = string(content)
		delete(fields, name)
	}
	if in.PDF == nil {
		return mail.ResumeEmailInput{}, mail.ErrInvalidPDF
	}
	if len(fields) > 0 {
		return mail.ResumeEmailInput{}, mail.ErrInvalidFields
	}
	return in, nil
}

func handleMailError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, mail.ErrInvalidSender):
		writeMailError(c, http.StatusBadRequest, 40001, mail.ErrInvalidSender.Error(), nil)
	case errors.Is(err, mail.ErrVerificationInvalid):
		writeMailError(c, http.StatusBadRequest, 40002, mail.ErrVerificationInvalid.Error(), nil)
	case errors.Is(err, mail.ErrInvalidFields):
		writeMailError(c, http.StatusBadRequest, mailBadFieldsCode, mail.ErrInvalidFields.Error(), nil)
	case errors.Is(err, mail.ErrInvalidRecipient):
		writeMailError(c, http.StatusBadRequest, 40004, mail.ErrInvalidRecipient.Error(), nil)
	case errors.Is(err, mail.ErrInvalidPDF):
		writeMailError(c, http.StatusBadRequest, 40005, mail.ErrInvalidPDF.Error(), nil)
	case errors.Is(err, mail.ErrNotFound):
		writeMailError(c, http.StatusNotFound, 40401, "resume not found", nil)
	case errors.Is(err, mail.ErrSenderUnverified):
		writeMailError(c, http.StatusConflict, 40901, mail.ErrSenderUnverified.Error(), nil)
	case errors.Is(err, mail.ErrIdempotencyConflict):
		writeMailError(c, http.StatusConflict, 40902, mail.ErrIdempotencyConflict.Error(), nil)
	case errors.Is(err, mail.ErrVerificationThrottled):
		writeMailError(c, http.StatusTooManyRequests, 42901, "please wait before requesting another verification code", nil)
	case errors.Is(err, mail.ErrUnavailable):
		writeMailError(c, http.StatusServiceUnavailable, 50301, mail.ErrUnavailable.Error(), err)
	case errors.Is(err, mail.ErrDeliveryUnknown):
		writeMailError(c, http.StatusBadGateway, 50202, mail.ErrDeliveryUnknown.Error(), err)
	case errors.Is(err, mail.ErrSMTPFailed):
		writeMailError(c, http.StatusBadGateway, 50201, mail.ErrSMTPFailed.Error(), err)
	default:
		writeMailError(c, http.StatusInternalServerError, 50001, "mail operation failed", err)
	}
}
