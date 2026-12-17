package handler

import (
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"github.com/InterstormPRO/interstorm/services/api/internal/apierr"
	agentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/agent"
	attachmentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/attachment"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/dto"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/middleware"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/presenter"
)

// This file implements the human- and agent-facing surface of an agent memory's
// files (migration 000141): putting them in, listing them (the memory list
// routes already carry them, see dto.AgentMemoryResponse.Files), downloading
// one and taking one back out.
//
// They are a separate route family rather than a multipart mode of the existing
// POST .../memories: once a request carries files its body is no longer JSON,
// and teaching the JSON route to read both would break the callers that are
// working today — the settings UI and the memory_save MCP tool.

// agentMemoryUploadOverhead leaves room for the multipart framing (boundaries,
// part headers, the text field) on top of the bytes themselves, so a request
// holding exactly the allowed volume is not refused for the wrapper's sake.
const agentMemoryUploadOverhead = 1 << 20

// agentMemoryUploadLimit is the most one request may carry: every file at the
// per-file ceiling, which is also the most a memory may hold. Bounding the body
// here rather than per part is what stops a request from making the API buffer
// more than the feature can ever store.
func agentMemoryUploadLimit() int64 {
	return int64(agentdom.MaxMemoryFilesPerMemory)*attachmentdom.MaxAttachmentContentSize + agentMemoryUploadOverhead
}

// AddMemoryWithFiles handles
// POST /projects/:projectId/agents/:agentId/memories/files — a person attaching
// files to a new memory from the agent's settings. The optional "content" field
// is the memory's text; a request may carry files alone.
func (h *AgentHandler) AddMemoryWithFiles(w http.ResponseWriter, r *http.Request) {
	projectID, agentID, err := h.parseAgentForProject(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	h.recordMemoryWithFiles(w, r, agentID, &projectID)
}

// AddGlobalAgentMemoryWithFiles handles
// POST /agents/:agentId/memories/files — the global (project-less) sibling.
func (h *AgentHandler) AddGlobalAgentMemoryWithFiles(w http.ResponseWriter, r *http.Request) {
	agentID, err := h.parseGlobalAgent(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	h.recordMemoryWithFiles(w, r, agentID, nil)
}

// SaveMyMemoryFile handles POST /agents/me/memories/files — the memory_save_file
// MCP tool. The scope comes from the form's project_id (or the query string),
// which the MCP server fills from INTERSTORM_PROJECT_ID; the calling agent's own
// API key is the whole authorization, as it is for every /agents/me route.
func (h *AgentHandler) SaveMyMemoryFile(w http.ResponseWriter, r *http.Request) {
	agentID, ok := middleware.AgentIDFromRequest(r)
	if !ok {
		presenter.Error(w, r, apierr.New(apierr.CodeUnauthenticated, "agent identity required"))
		return
	}
	content, files, projectID, ok := readMemoryUpload(w, r)
	if !ok {
		return
	}
	h.createMemoryWithFiles(w, r, agentID, projectID, content, files)
}

// recordMemoryWithFiles is the human tail of the two upload routes: the scope
// comes from the URL, so a project_id field in the body is ignored rather than
// honoured — a caller must not be able to move a file into another project's
// agent's memory by typing an id.
func (h *AgentHandler) recordMemoryWithFiles(w http.ResponseWriter, r *http.Request, agentID uuid.UUID, projectID *uuid.UUID) {
	content, files, _, ok := readMemoryUpload(w, r)
	if !ok {
		return
	}
	h.createMemoryWithFiles(w, r, agentID, projectID, content, files)
}

// createMemoryWithFiles stores the memory and its files and writes the result.
func (h *AgentHandler) createMemoryWithFiles(w http.ResponseWriter, r *http.Request, agentID uuid.UUID, projectID *uuid.UUID, content string, files []agentdom.MemoryFileInput) {
	memory, err := h.svc.SaveMemory(r.Context(), agentID, agentdom.SaveMemoryInput{
		ProjectID: projectID,
		AccountID: humanAttributionAccount(r),
		Content:   content,
		Files:     files,
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.Created(w, r, dto.MemoryFromEntity(memory))
}

// readMemoryUpload parses one "memory with files" request: an optional "content"
// text field and one or more file parts, named "files" (repeated) or "file" —
// the agent-self route is documented with the singular, the human routes with the
// plural, and accepting both keeps one parser for all three.
//
// Returns the scope the body asked for, which only the agent-self route acts on.
// The second value is false when the request was already answered with an error.
func readMemoryUpload(w http.ResponseWriter, r *http.Request) (content string, files []agentdom.MemoryFileInput, projectID *uuid.UUID, ok bool) {
	r.Body = http.MaxBytesReader(w, r.Body, agentMemoryUploadLimit())
	// The in-memory threshold is one file's ceiling: a part at or below it is
	// held in RAM, anything past it spills to a temp file instead of doubling the
	// process's footprint.
	if err := r.ParseMultipartForm(attachmentdom.MaxAttachmentContentSize); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			presenter.Error(w, r, attachmentdom.ErrAttachmentTooLarge)
			return "", nil, nil, false
		}
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "a multipart/form-data body is required"))
		return "", nil, nil, false
	}

	content = strings.TrimSpace(r.FormValue("content"))
	raw := r.FormValue("project_id")
	if raw == "" {
		// The agent-self route is also reachable as a plain query parameter, which
		// is what an MCP client that never builds a form falls back to.
		raw = r.URL.Query().Get("project_id")
	}
	if raw != "" {
		id, err := uuid.Parse(raw)
		if err != nil {
			presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "project_id must be a UUID"))
			return "", nil, nil, false
		}
		projectID = &id
	}

	headers := r.MultipartForm.File["files"]
	if len(headers) == 0 {
		headers = r.MultipartForm.File["file"]
	}
	if len(headers) == 0 {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, `a multipart "files" field is required`))
		return "", nil, nil, false
	}
	if len(headers) > agentdom.MaxMemoryFilesPerMemory {
		presenter.Error(w, r, agentdom.ErrMemoryFileCountExceeded)
		return "", nil, nil, false
	}

	files = make([]agentdom.MemoryFileInput, 0, len(headers))
	for _, header := range headers {
		file, err := header.Open()
		if err != nil {
			presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "an uploaded file could not be opened"))
			return "", nil, nil, false
		}
		// One byte past the limit, so an oversized file is refused rather than
		// silently truncated into a corrupt stored object.
		data, err := io.ReadAll(io.LimitReader(file, attachmentdom.MaxAttachmentContentSize+1))
		_ = file.Close()
		if err != nil {
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) {
				presenter.Error(w, r, attachmentdom.ErrAttachmentTooLarge)
				return "", nil, nil, false
			}
			presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "an uploaded file could not be read"))
			return "", nil, nil, false
		}
		// A browser labels almost everything application/octet-stream, which says
		// nothing; let the service infer the type from the extension instead.
		contentType := strings.TrimSpace(header.Header.Get("Content-Type"))
		if strings.EqualFold(contentType, "application/octet-stream") {
			contentType = ""
		}
		files = append(files, agentdom.MemoryFileInput{
			FileName:    header.Filename,
			ContentType: contentType,
			Data:        data,
		})
	}
	return content, files, projectID, true
}

// --- Memory file downloads ---------------------------------------------------

// GetMemoryFileContent handles
// GET /projects/:projectId/agents/:agentId/memories/files/:fileId/content.
func (h *AgentHandler) GetMemoryFileContent(w http.ResponseWriter, r *http.Request) {
	_, agentID, err := h.parseAgentForProject(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	h.writeMemoryFileContent(w, r, agentID)
}

// GetGlobalAgentMemoryFileContent handles
// GET /agents/:agentId/memories/files/:fileId/content.
func (h *AgentHandler) GetGlobalAgentMemoryFileContent(w http.ResponseWriter, r *http.Request) {
	agentID, err := h.parseGlobalAgent(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	h.writeMemoryFileContent(w, r, agentID)
}

// GetMyMemoryFileContent handles GET /agents/me/memories/files/:fileId/content —
// the same bytes the agent-runner pulls into a working directory and the
// get_memory_file MCP tool reads inline.
func (h *AgentHandler) GetMyMemoryFileContent(w http.ResponseWriter, r *http.Request) {
	agentID, ok := middleware.AgentIDFromRequest(r)
	if !ok {
		presenter.Error(w, r, apierr.New(apierr.CodeUnauthenticated, "agent identity required"))
		return
	}
	h.writeMemoryFileContent(w, r, agentID)
}

// writeMemoryFileContent is the shared tail of the three download routes: the id
// comes from the URL, the agent from whatever authorized the route, and the
// service answers not-found for an id belonging to somebody else's agent.
// ?download=1 forces the browser to save rather than preview, as it does for a
// conversation attachment.
func (h *AgentHandler) writeMemoryFileContent(w http.ResponseWriter, r *http.Request, agentID uuid.UUID) {
	fileID, err := parseParamUUID(r, "fileId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	data, fileName, contentType, err := h.svc.ReadMemoryFile(r.Context(), agentID, fileID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	writeAttachmentBytes(w, fileName, contentType, r.URL.Query().Get("download") == "1", data)
}

// --- Memory file deletion -----------------------------------------------------

// DeleteMemoryFile handles
// DELETE /projects/:projectId/agents/:agentId/memories/:memoryId/files/:fileId.
func (h *AgentHandler) DeleteMemoryFile(w http.ResponseWriter, r *http.Request) {
	_, agentID, err := h.parseAgentForProject(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	h.forgetMemoryFile(w, r, agentID)
}

// DeleteGlobalAgentMemoryFile handles
// DELETE /agents/:agentId/memories/:memoryId/files/:fileId.
func (h *AgentHandler) DeleteGlobalAgentMemoryFile(w http.ResponseWriter, r *http.Request) {
	agentID, err := h.parseGlobalAgent(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	h.forgetMemoryFile(w, r, agentID)
}

// forgetMemoryFile is the shared tail. Both ids come from the URL and both are
// used: the memory scopes the delete, the agent the service checks ownership
// against, so an id copied from another agent's memory resolves as not found.
func (h *AgentHandler) forgetMemoryFile(w http.ResponseWriter, r *http.Request, agentID uuid.UUID) {
	memoryID, err := parseParamUUID(r, "memoryId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	fileID, err := parseParamUUID(r, "fileId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	if err := h.svc.DeleteMemoryFile(r.Context(), agentID, memoryID, fileID); err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, map[string]any{"message": "memory file removed"})
}
