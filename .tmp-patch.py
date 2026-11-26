import io
import sys

path = "/home/aleksey/paca/services/api/internal/transport/http/handler/attachment_handler.go"
with io.open(path, "r", encoding="utf-8", newline="") as f:
    src = f.read()

start_marker = "// GetAttachmentContent handles GET"
end_marker = "// DeleteTaskAttachment handles DELETE"
start = src.index(start_marker)
end = src.index(end_marker)

new_block = '''// GetAttachmentContent handles GET /projects/:projectId/tasks/:taskId/attachments/:attachmentId/content.
// Unlike GetDownloadURL, this streams the file's bytes directly through the
// API rather than handing back a presigned object-store URL, which is the
// right path for server-side callers (e.g. the MCP server) that may not have
// network access to the object store's public-facing endpoint.
//
// contentType comes from attacker-controlled upload metadata, so the response
// always forces X-Content-Type-Options: nosniff. By default it is also a
// forced download; the two preview modes below are the only inline forms, and
// both go through the same allow-list + CSP gate the conversation artifacts
// use:
//   - ?preview=1 serves the file itself inline when its type is safe to render
//     (images, PDF, text, sandboxed HTML/SVG) and stays a download otherwise.
//   - ?preview=pdf serves a LibreOffice-rendered PDF of an Office document,
//     which is how task attachments get the same in-app preview dialog the
//     chat artifacts already have.
func (h *AttachmentHandler) GetAttachmentContent(w http.ResponseWriter, r *http.Request) {
\tprojectID, err := parseProjectID(r)
\tif err != nil {
\t\tpresenter.Error(w, r, err)
\t\treturn
\t}
\ttaskID, err := parseTaskID(r)
\tif err != nil {
\t\tpresenter.Error(w, r, err)
\t\treturn
\t}
\tattachmentID, err := parseAttachmentID(r)
\tif err != nil {
\t\tpresenter.Error(w, r, err)
\t\treturn
\t}

\tif mode := r.URL.Query().Get(previewQuery); mode != "" {
\t\th.writeAttachmentPreview(w, r, projectID, taskID, attachmentID, mode)
\t\treturn
\t}

\tdata, contentType, err := h.svc.GetAttachmentContent(r.Context(), projectID, taskID, attachmentID)
\tif err != nil {
\t\tpresenter.Error(w, r, err)
\t\treturn
\t}

\tif contentType == "" {
\t\tcontentType = "application/octet-stream"
\t}
\tw.Header().Set("Content-Type", contentType)
\tw.Header().Set("X-Content-Type-Options", "nosniff")
\tw.Header().Set("Content-Disposition", "attachment")
\tw.WriteHeader(http.StatusOK)
\t_, _ = w.Write(data)
}

// writeAttachmentPreview serves one of the two inline preview modes of a task
// attachment (see GetAttachmentContent). The attachment row is read first: the
// PDF mode needs the file name and type the converter keys off.
func (h *AttachmentHandler) writeAttachmentPreview(w http.ResponseWriter, r *http.Request, projectID, taskID, attachmentID uuid.UUID, mode string) {
\ta, err := h.svc.GetTaskAttachment(r.Context(), projectID, taskID, attachmentID)
\tif err != nil {
\t\tpresenter.Error(w, r, err)
\t\treturn
\t}
\tfileID := attachmentID
\tfileName, contentType := "", ""
\tif a.File != nil {
\t\tfileID = a.File.ID
\t\tfileName = a.File.FileName
\t\tcontentType = a.File.ContentType
\t}

\tswitch mode {
\tcase "pdf":
\t\twriteOfficePreview(w, r, h.previewSvc, fileID, fileName, contentType, func(ctx context.Context) ([]byte, error) {
\t\t\tdata, _, err := h.svc.GetAttachmentContent(ctx, projectID, taskID, attachmentID)
\t\t\treturn data, err
\t\t})
\tcase "1":
\t\tdata, storedType, err := h.svc.GetAttachmentContent(r.Context(), projectID, taskID, attachmentID)
\t\tif err != nil {
\t\t\tpresenter.Error(w, r, err)
\t\t\treturn
\t\t}
\t\tif storedType == "" {
\t\t\tstoredType = contentType
\t\t}
\t\twriteAttachmentBytes(w, fileName, storedType, false, data)
\tdefault:
\t\tpresenter.Error(w, r, apierr.New(apierr.CodeBadRequest, `unknown "preview" mode`))
\t}
}

'''

src = src[:start] + new_block + src[end:]

# context import
src = src.replace(
    'import (\n\t"net/http"\n\t"time"',
    'import (\n\t"context"\n\t"net/http"\n\t"time"',
    1,
)

with io.open(path, "w", encoding="utf-8", newline="\n") as f:
    f.write(src)
print("patched", len(src))
