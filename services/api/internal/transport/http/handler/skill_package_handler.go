package handler

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"

	skillpkgdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/skillpkg"
	skillpkgsvc "github.com/InterstormPRO/interstorm/services/api/internal/service/skillpkg"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/dto"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/presenter"
)

// SkillPackageHandler serves the workspace skill catalog: multi-file skills
// (a SKILL.md manifest plus scripts, templates and assets) that any agent can
// then attach.
//
// Reading the catalog is open to any authenticated caller — it is workspace
// content, like the bundled skill listing — while importing and deleting need
// agents:write, the same tier that already governs an agent's own skills.
type SkillPackageHandler struct {
	svc *skillpkgsvc.Service
}

// NewSkillPackageHandler returns a SkillPackageHandler.
func NewSkillPackageHandler(svc *skillpkgsvc.Service) *SkillPackageHandler {
	return &SkillPackageHandler{svc: svc}
}

// uploadBodyLimit caps the multipart body of an upload: the catalog's own
// per-package budget plus room for multipart framing. Anything larger is
// rejected before it is buffered.
const uploadBodyLimit = skillpkgdom.MaxTotalSize + (4 << 20)

// List handles GET /skill-packages.
func (h *SkillPackageHandler) List(w http.ResponseWriter, r *http.Request) {
	pkgs, err := h.svc.List(r.Context())
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.SkillPackageListFromEntities(pkgs))
}

// Get handles GET /skill-packages/:packageId — the entry plus its file list
// and manifest.
func (h *SkillPackageHandler) Get(w http.ResponseWriter, r *http.Request) {
	id, err := parseParamUUID(r, "packageId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	pkg, err := h.svc.Get(r.Context(), id)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.SkillPackageDetailFromEntity(pkg))
}

// Delete handles DELETE /skill-packages/:packageId.
//
// An entry that agents still attach is refused with SKILL_PACKAGE_IN_USE
// unless the caller passes ?detach=true — the confirmation the catalog shows
// after counting the usages. With detach, the agents keep the manifest text
// they were configured with and lose the package's files.
func (h *SkillPackageHandler) Delete(w http.ResponseWriter, r *http.Request) {
	id, err := parseParamUUID(r, "packageId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	detach := r.URL.Query().Get("detach") == "true"
	if err := h.svc.Delete(r.Context(), id, detach); err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, map[string]any{"message": "skill package deleted"})
}

// Refresh handles POST /skill-packages/:packageId/refresh — a re-import from
// the Git coordinates the entry was created with. The answer carries the
// entry as it now stands plus the files that appeared, changed or vanished.
func (h *SkillPackageHandler) Refresh(w http.ResponseWriter, r *http.Request) {
	id, err := parseParamUUID(r, "packageId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	res, err := h.svc.Refresh(r.Context(), id)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.SkillPackageRefreshFromResult(res))
}

// Upload handles POST /skill-packages/upload — a multipart form carrying
// either a .zip in "file" or a folder's contents as repeated "files" fields
// whose names are the paths relative to the skill's root (what a browser's
// directory picker sends). Both end up as the same file tree, so the rest of
// the pipeline does not care which one arrived.
func (h *SkillPackageHandler) Upload(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, uploadBodyLimit)
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			presenter.Error(w, r, fmt.Errorf("%w: the upload is larger than %d MiB", skillpkgdom.ErrTooLarge, uploadBodyLimit>>20))
			return
		}
		presenter.Error(w, r, fmt.Errorf("%w: the upload is not a readable multipart form: %v", skillpkgdom.ErrUnsupportedSource, err))
		return
	}
	defer func() { _ = r.MultipartForm.RemoveAll() }()

	if headers := r.MultipartForm.File["file"]; len(headers) > 0 {
		data, err := readUploadedFile(headers[0], uploadBodyLimit)
		if err != nil {
			presenter.Error(w, r, err)
			return
		}
		pkg, err := h.svc.ImportZip(r.Context(), data, humanAttributionAccount(r))
		if err != nil {
			presenter.Error(w, r, err)
			return
		}
		presenter.Created(w, r, dto.SkillPackageDetailFromEntity(pkg))
		return
	}

	if headers := r.MultipartForm.File["files"]; len(headers) > 0 {
		files := make([]skillpkgdom.File, 0, len(headers))
		for _, header := range headers {
			content, err := readUploadedFile(header, skillpkgdom.MaxFileSize)
			if err != nil {
				presenter.Error(w, r, err)
				return
			}
			// The browser sends the file's path inside the chosen directory as
			// its form-file name — that is the skill's relative path.
			files = append(files, skillpkgdom.File{Path: header.Filename, Content: content})
		}
		pkg, err := h.svc.ImportFiles(r.Context(), files, humanAttributionAccount(r))
		if err != nil {
			presenter.Error(w, r, err)
			return
		}
		presenter.Created(w, r, dto.SkillPackageDetailFromEntity(pkg))
		return
	}

	presenter.Error(w, r, fmt.Errorf("%w: send a .zip as \"file\" or a folder's files as \"files\"", skillpkgdom.ErrEmpty))
}

// ImportGit handles POST /skill-packages/import — the "repository + path +
// branch" form.
func (h *SkillPackageHandler) ImportGit(w http.ResponseWriter, r *http.Request) {
	var req dto.ImportSkillFromGitRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		presenter.Error(w, r, err)
		return
	}
	pkg, err := h.svc.ImportGit(r.Context(), skillpkgsvc.GitImportInput{
		RepositoryURL: req.RepositoryURL,
		Path:          req.Path,
		Ref:           req.Ref,
		CreatedBy:     humanAttributionAccount(r),
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.Created(w, r, dto.SkillPackageDetailFromEntity(pkg))
}

// readUploadedFile reads one form file, refusing anything over limit instead
// of buffering it.
func readUploadedFile(header *multipart.FileHeader, limit int64) ([]byte, error) {
	f, err := header.Open()
	if err != nil {
		return nil, fmt.Errorf("%w: cannot read the uploaded file: %v", skillpkgdom.ErrUnsupportedSource, err)
	}
	defer func() { _ = f.Close() }()
	content, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, fmt.Errorf("%w: cannot read the uploaded file: %v", skillpkgdom.ErrUnsupportedSource, err)
	}
	if int64(len(content)) > limit {
		return nil, fmt.Errorf("%w: %s is larger than %d MiB", skillpkgdom.ErrTooLarge, header.Filename, limit>>20)
	}
	return content, nil
}
