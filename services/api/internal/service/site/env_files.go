package sitesvc

// Everything the site service needs to put inside an environment used to travel as
// an exec argument: base64 the bytes, then append them to a staging file 64KB at a
// time, because the kernel caps one exec argument at 128KB and exec was the only
// filesystem surface agent-runner exposed. A 5MB picture cost ~80 sequential
// HTTP→runner→exec round trips before the script that reads it ever ran, which is
// most of why an import or an upload felt like it was hanging.
//
// agent-runner now exposes the primitive the sandbox backends already had
// (POST /internal/environments/{id}/files → sandbox.EnvironmentBackend.
// CopyToEnvironment), so a payload is one request and one exec instead of N+1.
//
// The staging files keep their base64 encoding: the in-environment scripts
// (images-write.mjs, save.mjs) read a base64 file and decode it themselves. tar
// carries binary fine, so the encoding is no longer required by the transport — but
// rewriting the scripts to read raw bytes would change two surfaces at once for no
// remaining gain, and the scripts are the validated half of every write.

import (
	"archive/tar"
	"bytes"
	"context"
	"fmt"
	"path"
	"sort"
	"time"

	"github.com/google/uuid"

	environmentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/environment"
	sitedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/site"
)

// envScratchDir is where the site service stages the files an in-environment script
// then reads. /tmp because it is outside every site's workspace: a staging file is
// never committed, never served by Astro, and never collides with a project path.
const envScratchDir = "/tmp"

// buildTar packs files (member name → contents) into a tar archive. Names are
// written as bare relative members in sorted order, so two runs of the same call
// produce the same bytes.
func buildTar(files map[string][]byte) ([]byte, error) {
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)

	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for _, name := range names {
		// path.Clean on "/"+name collapses any "../" a caller could otherwise
		// carry into a member name; the leading slash is then dropped so the
		// archive holds plain relative members, which is what an extractor
		// unpacking into a destination directory expects.
		member := path.Clean("/" + name)[1:]
		if member == "" {
			return nil, fmt.Errorf("%w: empty staging file name", sitedom.ErrContentExecFailed)
		}
		content := files[name]
		hdr := &tar.Header{
			Name:    member,
			Mode:    0o644,
			Size:    int64(len(content)),
			ModTime: time.Unix(0, 0),
			Format:  tar.FormatGNU,
		}
		if err := tw.WriteHeader(hdr); err != nil {
			return nil, fmt.Errorf("%w: write staging header: %v", sitedom.ErrContentExecFailed, err)
		}
		if _, err := tw.Write(content); err != nil {
			return nil, fmt.Errorf("%w: write staging file: %v", sitedom.ErrContentExecFailed, err)
		}
	}
	if err := tw.Close(); err != nil {
		return nil, fmt.Errorf("%w: close staging archive: %v", sitedom.ErrContentExecFailed, err)
	}
	return buf.Bytes(), nil
}

// uploadFiles lands files inside the environment's destDir in one request.
func uploadFiles(ctx context.Context, envs siteEnvironmentAccess, projectID uuid.UUID, env *environmentdom.Environment, destDir string, files map[string][]byte) error {
	archive, err := buildTar(files)
	if err != nil {
		return err
	}
	if err := envs.CopyToEnvironment(ctx, projectID, env.ID, destDir, bytes.NewReader(archive)); err != nil {
		return fmt.Errorf("%w: stage files in the environment: %v", sitedom.ErrContentExecFailed, err)
	}
	return nil
}

// uploadTar is the site service's half of uploadFiles, bound to the environment the
// content operation is already running against.
func (s *Service) uploadTar(ctx context.Context, site *sitedom.Site, env *environmentdom.Environment, destDir string, files map[string][]byte) error {
	return uploadFiles(ctx, s.contentEnv, site.ProjectID, env, destDir, files)
}

// uploadTar is Provisioner's same half — the duplicate path ships a whole archived
// workspace through it.
func (p *Provisioner) uploadTar(ctx context.Context, site *sitedom.Site, env *environmentdom.Environment, destDir string, files map[string][]byte) error {
	return uploadFiles(ctx, p.envs, site.ProjectID, env, destDir, files)
}
