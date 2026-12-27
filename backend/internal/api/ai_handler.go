// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/networkini/findiff/backend/internal/adapters"
	"github.com/networkini/findiff/backend/internal/ai"
	"github.com/networkini/findiff/backend/internal/auth"
	"github.com/networkini/findiff/backend/internal/store"
)

type autoProfileRequest struct {
	TableName string `json:"table_name"`
	Language  string `json:"language,omitempty"`
}

// handleAIAutoProfile samples up to 5 live rows from the given table and
// asks the configured LLM to suggest a business_label/category/description
// — the suggestion is returned for the user to review, never saved directly
// (the Schema Manager UI applies it via the normal upsert-table-mapping call
// with is_ai_generated=true once the user accepts it).
func (s *Server) handleAIAutoProfile(w http.ResponseWriter, r *http.Request) {
	databaseID := chi.URLParam(r, "id")

	var req autoProfileRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.TableName == "" {
		writeError(w, http.StatusBadRequest, "table_name is required")
		return
	}

	// Long timeout: a local reasoning model (LM Studio, Ollama) can take
	// minutes to respond, and a short deadline here would abort a request
	// that was actually still in progress, not stuck.
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
	defer cancel()

	adapter, dbCfg, err := s.openAdapter(ctx, databaseID)
	if dbCfg == nil {
		writeError(w, http.StatusNotFound, "database not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusBadGateway, "connection failed: "+err.Error())
		return
	}
	defer adapter.Close()

	scanned, err := adapter.GetMetadata(ctx)
	if err != nil {
		writeError(w, http.StatusBadGateway, "reading the table list failed: "+err.Error())
		return
	}
	if _, ok := adapters.Readable(scanned)[req.TableName]; !ok {
		writeError(w, http.StatusBadRequest, adapters.ErrUnknownTable(req.TableName).Error())
		return
	}

	rows, err := adapter.FetchTableRows(ctx, req.TableName)
	if err != nil {
		writeError(w, http.StatusBadGateway, "failed to sample rows: "+err.Error())
		return
	}

	var columns []string
	if len(rows) > 0 {
		for col := range rows[0] {
			columns = append(columns, col)
		}
	}

	suggestion, err := s.ai.AutoProfileTable(ctx, req.TableName, columns, rows, req.Language)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}

	writeJSON(w, http.StatusOK, suggestion)
}

// --- Conversations ---

type conversationResponse struct {
	ID         string  `json:"id"`
	Title      string  `json:"title"`
	DatabaseID *string `json:"database_id,omitempty"`
	CreatedAt  string  `json:"created_at"`
	UpdatedAt  string  `json:"updated_at"`
}

func toConversationResponse(c store.AIConversation) conversationResponse {
	return conversationResponse{
		ID: c.ID, Title: c.Title, DatabaseID: c.DatabaseID,
		CreatedAt: c.CreatedAt.Format(time.RFC3339), UpdatedAt: c.UpdatedAt.Format(time.RFC3339),
	}
}

// ownConversation loads the conversation named in the address if it belongs to
// the signed-in user, and otherwise writes the error and returns nil. Someone
// else's conversation answers exactly like one that does not exist, also to an
// administrator. Conversations from before owners were recorded have none; they
// are left to administrators. Every route that names a conversation must use it.
func (s *Server) ownConversation(w http.ResponseWriter, r *http.Request) *store.AIConversation {
	conv, err := s.store.GetAIConversation(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return nil
	}
	if u, ok := currentUser(r); ok && conv != nil {
		if conv.UserID == nil && u.Role == auth.RoleAdmin || conv.UserID != nil && *conv.UserID == u.ID {
			return conv
		}
	}
	writeError(w, http.StatusNotFound, "conversation not found")
	return nil
}

func (s *Server) handleListAIConversations(w http.ResponseWriter, r *http.Request) {
	u, ok := currentUser(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	conversations, err := s.store.ListAIConversations(r.Context(), u.ID, u.Role == auth.RoleAdmin)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	resp := make([]conversationResponse, len(conversations))
	for i, c := range conversations {
		resp[i] = toConversationResponse(c)
	}
	writeJSON(w, http.StatusOK, resp)
}

type createConversationRequest struct {
	DatabaseID *string `json:"database_id"`
}

func (s *Server) handleCreateAIConversation(w http.ResponseWriter, r *http.Request) {
	u, ok := currentUser(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	var req createConversationRequest
	_ = json.NewDecoder(r.Body).Decode(&req) // body is optional

	id, err := s.store.CreateAIConversation(r.Context(), u.ID, "", req.DatabaseID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"id": id})
}

type messageResponse struct {
	ID        string `json:"id"`
	Role      string `json:"role"`
	Content   string `json:"content"`
	CreatedAt string `json:"created_at"`
}

type attachmentResponse struct {
	ID          string  `json:"id"`
	MessageID   *string `json:"message_id,omitempty"`
	Filename    string  `json:"filename"`
	ContentType string  `json:"content_type"`
	SizeBytes   int64   `json:"size_bytes"`
	Readable    bool    `json:"readable"`
	CreatedAt   string  `json:"created_at"`
}

type conversationDetailResponse struct {
	conversationResponse
	Messages    []messageResponse    `json:"messages"`
	Attachments []attachmentResponse `json:"attachments"`
}

func (s *Server) handleGetAIConversation(w http.ResponseWriter, r *http.Request) {
	conv := s.ownConversation(w, r)
	if conv == nil {
		return
	}
	id := conv.ID

	messages, err := s.store.ListAIMessages(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	attachments, err := s.store.ListAIAttachments(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	msgResp := make([]messageResponse, len(messages))
	for i, m := range messages {
		msgResp[i] = messageResponse{ID: m.ID, Role: m.Role, Content: m.Content, CreatedAt: m.CreatedAt.Format(time.RFC3339)}
	}
	attResp := make([]attachmentResponse, len(attachments))
	for i, a := range attachments {
		attResp[i] = attachmentResponse{
			ID: a.ID, MessageID: a.MessageID, Filename: a.Filename, ContentType: a.ContentType, SizeBytes: a.SizeBytes,
			Readable: ai.IsAttachmentReadable(a.Filename, a.ContentType), CreatedAt: a.CreatedAt.Format(time.RFC3339),
		}
	}

	writeJSON(w, http.StatusOK, conversationDetailResponse{
		conversationResponse: toConversationResponse(*conv),
		Messages:             msgResp,
		Attachments:          attResp,
	})
}

type renameConversationRequest struct {
	Title string `json:"title"`
}

func (s *Server) handleRenameAIConversation(w http.ResponseWriter, r *http.Request) {
	conv := s.ownConversation(w, r)
	if conv == nil {
		return
	}
	id := conv.ID

	var req renameConversationRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Title == "" {
		writeError(w, http.StatusBadRequest, "title is required")
		return
	}

	if err := s.store.RenameAIConversation(r.Context(), id, req.Title); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleDeleteAIConversation(w http.ResponseWriter, r *http.Request) {
	conv := s.ownConversation(w, r)
	if conv == nil {
		return
	}
	id := conv.ID

	attachments, err := s.store.ListAIAttachments(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	for _, a := range attachments {
		_ = s.ai.DeleteAttachmentFile(a) // best-effort; a missing file is not fatal
	}

	if err := s.store.DeleteAIConversation(r.Context(), id); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

type sendMessageRequest struct {
	Question string `json:"question"`
	Language string `json:"language,omitempty"`
}

// handleSendAIMessage answers a free-form question within a conversation,
// grounded in recent diff_events/app_events (FinDiff's whole-app diagnostic
// trail), the conversation's own prior turns, and any attached files —
// then persists both the question and the answer so the conversation
// survives a page reload or the drawer being closed.
func (s *Server) handleSendAIMessage(w http.ResponseWriter, r *http.Request) {
	conv := s.ownConversation(w, r)
	if conv == nil {
		return
	}
	conversationID := conv.ID

	var req sendMessageRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Question == "" {
		writeError(w, http.StatusBadRequest, "question is required")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
	defer cancel()

	history, err := s.store.ListAIMessages(ctx, conversationID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	databaseID := ""
	if conv.DatabaseID != nil {
		databaseID = *conv.DatabaseID
	}
	diffEvents, err := s.store.ListDiffEvents(ctx, store.DiffEventFilter{DatabaseID: databaseID, Limit: 50})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	appEvents, err := s.store.ListRecentAppEvents(ctx, 50)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	attachments, err := s.store.ListAIAttachments(ctx, conversationID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	attachmentContext := make([]string, 0, len(attachments))
	for _, a := range attachments {
		text, err := s.ai.ReadAttachmentForPrompt(a)
		if err != nil {
			continue // an unreadable attachment shouldn't block the whole chat
		}
		attachmentContext = append(attachmentContext, text)
	}

	if _, err := s.store.InsertAIMessage(ctx, conversationID, "user", req.Question); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	if r.URL.Query().Get("stream") == "1" {
		s.streamAIAnswer(w, ctx, conversationID, req, diffEvents, appEvents, history, attachmentContext)
		return
	}

	answer, err := s.ai.RootCauseChat(ctx, req.Question, diffEvents, appEvents, history, attachmentContext, req.Language)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}

	msgID, err := s.saveAIAnswer(ctx, conversationID, req.Question, answer)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"message_id": msgID, "answer": answer})
}

// saveAIAnswer persists a finished assistant answer and titles an untitled
// conversation from the first question.
func (s *Server) saveAIAnswer(ctx context.Context, conversationID, question, answer string) (string, error) {
	msgID, err := s.store.InsertAIMessage(ctx, conversationID, "assistant", answer)
	if err != nil {
		return "", err
	}
	_ = s.store.TouchAIConversation(ctx, conversationID)

	title := question
	if len(title) > 80 {
		title = title[:80] + "…"
	}
	_ = s.store.RenameAIConversationIfUntitled(ctx, conversationID, title)
	return msgID, nil
}

// streamAIAnswer answers over Server-Sent Events so a slow (local, reasoning)
// model shows progress instead of a spinner for minutes. Events:
//
//	delta  {"text": "..."}                 a piece of the answer
//	done   {"message_id": "...", "answer"} the complete, persisted answer
//	error  {"error": "..."}                failure; nothing is persisted
//
// Only a complete answer is saved: if the client disconnects or the provider
// fails mid-stream, the partial text is discarded rather than stored as if it
// were the model's answer. The response status is 200 once streaming starts, so
// failures (including a missing provider config) are reported as error events.
func (s *Server) streamAIAnswer(w http.ResponseWriter, ctx context.Context, conversationID string, req sendMessageRequest, diffEvents []store.DiffEvent, appEvents []store.AppEvent, history []store.AIMessage, attachmentContext []string) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "streaming is not supported by this connection")
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("X-Accel-Buffering", "no") // ask reverse proxies (nginx) not to buffer the stream
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	send := func(event string, v interface{}) {
		b, _ := json.Marshal(v)
		fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, b)
		flusher.Flush()
	}

	answer, err := s.ai.RootCauseChatStream(ctx, req.Question, diffEvents, appEvents, history, attachmentContext, req.Language, func(piece string) {
		send("delta", map[string]string{"text": piece})
	})
	if err != nil {
		send("error", map[string]string{"error": err.Error()})
		return
	}
	if strings.TrimSpace(answer) == "" {
		send("error", map[string]string{"error": "the AI provider returned an empty answer"})
		return
	}
	// Persist with a fresh context: the client may just have disconnected after
	// the last piece, and a complete answer is worth keeping.
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	msgID, err := s.saveAIAnswer(saveCtx, conversationID, req.Question, answer)
	if err != nil {
		send("error", map[string]string{"error": err.Error()})
		return
	}
	send("done", map[string]string{"message_id": msgID, "answer": answer})
}

// handleUploadAIAttachment accepts a raw file body (not multipart — the
// frontend sends the file directly with its name/type in headers, which
// is simpler than constructing multipart/form-data for a single file) and
// enforces the configurable max upload size server-side via
// http.MaxBytesReader, not just client-side validation.
func (s *Server) handleUploadAIAttachment(w http.ResponseWriter, r *http.Request) {
	conv := s.ownConversation(w, r)
	if conv == nil {
		return
	}
	conversationID := conv.ID

	maxBytes, err := s.ai.MaxUploadBytes(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	filename := r.URL.Query().Get("filename")
	if filename == "" {
		writeError(w, http.StatusBadRequest, "filename query parameter is required")
		return
	}
	contentType := r.Header.Get("Content-Type")

	r.Body = http.MaxBytesReader(w, r.Body, maxBytes)
	attachment, err := s.ai.SaveAttachment(r.Context(), conversationID, "", filename, contentType, r.Body)
	if err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			writeError(w, http.StatusRequestEntityTooLarge, "file exceeds the configured upload size limit")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	writeJSON(w, http.StatusOK, attachmentResponse{
		ID: attachment.ID, Filename: attachment.Filename, ContentType: attachment.ContentType,
		SizeBytes: attachment.SizeBytes, Readable: ai.IsAttachmentReadable(attachment.Filename, attachment.ContentType),
		CreatedAt: attachment.CreatedAt.Format(time.RFC3339),
	})
}
