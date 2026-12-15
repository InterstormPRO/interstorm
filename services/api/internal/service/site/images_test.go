package sitesvc

// The image library's service half (slice J): name validation, the chunked
// upload, the metadata patch and the delete — all against the fake exec.

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"testing"

	sitedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/site"
)

func TestValidateSiteImageName(t *testing.T) {
	valid := []string{"hero.jpg", "photo.jpeg", "logo.png", "pic.webp", "anim.gif", "icon.svg", "shot.avif"}
	for _, name := range valid {
		if err := validateSiteImageName(name); err != nil {
			t.Errorf("validateSiteImageName(%q) = %v, want nil", name, err)
		}
	}
	invalid := []string{
		"",
		"../escape.jpg",
		"a/b.jpg",
		`back\slash.jpg`,
		".hidden.png",
		"noext",
		"script.exe",
	}
	for _, name := range invalid {
		if err := validateSiteImageName(name); !errors.Is(err, sitedom.ErrSiteImageInvalid) {
			t.Errorf("validateSiteImageName(%q) = %v, want ErrSiteImageInvalid", name, err)
		}
	}
}

func TestListSiteImages(t *testing.T) {
	envs := &fakeContentEnvs{
		env: runningEnv(),
		responses: map[string]func(string) (string, int, error){
			"node /tmp/paca-site-content/images-list.mjs": func(string) (string, int, error) {
				return `{"images":[{"name":"hero.jpg","url":"/images/hero.jpg","size":123,"alt":"Hero"}]}`, 0, nil
			},
		},
	}
	svc, _, site := contentReadySite(t, envs)
	images, err := svc.ListSiteImages(context.Background(), site.ProjectID, site.ID)
	if err != nil {
		t.Fatalf("ListSiteImages: %v", err)
	}
	if len(images) != 1 || images[0].Name != "hero.jpg" || images[0].Size != 123 {
		t.Fatalf("unexpected listing: %+v", images)
	}
	if images[0].Alt == nil || *images[0].Alt != "Hero" {
		t.Fatalf("expected the alt detail, got %+v", images[0])
	}
}

func TestUploadSiteImageChunksAndWrites(t *testing.T) {
	envs := &fakeContentEnvs{
		env: runningEnv(),
		responses: map[string]func(string) (string, int, error){
			"node /tmp/paca-site-content/images-write.mjs": func(string) (string, int, error) {
				return `{"ok":true,"name":"hero.jpg","size":3}`, 0, nil
			},
		},
	}
	svc, _, site := contentReadySite(t, envs)
	content := []byte("abc")
	image, err := svc.UploadSiteImage(context.Background(), site.ProjectID, site.ID, sitedom.UploadSiteImageInput{
		Name:       "hero.jpg",
		ContentB64: base64.StdEncoding.EncodeToString(content),
		ContentLen: int64(len(content)),
	})
	if err != nil {
		t.Fatalf("UploadSiteImage: %v", err)
	}
	if image.Name != "hero.jpg" || image.URL != "/images/hero.jpg" || image.Size != 3 {
		t.Fatalf("unexpected uploaded image: %+v", image)
	}
	// The content rode the staging file: at least the write exec ran, and
	// the staging appends preceded it.
	var staged, written bool
	for _, script := range envs.execs {
		if strings.Contains(script, "paca-image-upload.b64") {
			staged = true
		}
		if strings.Contains(script, "node /tmp/paca-site-content/images-write.mjs") {
			written = true
		}
	}
	if !staged || !written {
		t.Fatalf("expected staging appends and the write exec, got %v", envs.execs)
	}
}

func TestUploadSiteImageRefusesBadName(t *testing.T) {
	envs := &fakeContentEnvs{env: runningEnv()}
	svc, _, site := contentReadySite(t, envs)
	_, err := svc.UploadSiteImage(context.Background(), site.ProjectID, site.ID, sitedom.UploadSiteImageInput{
		Name:       "../escape.jpg",
		ContentB64: base64.StdEncoding.EncodeToString([]byte("abc")),
		ContentLen: 3,
	})
	if !errors.Is(err, sitedom.ErrSiteImageInvalid) {
		t.Fatalf("expected ErrSiteImageInvalid, got %v", err)
	}
	if len(envs.execs) != 0 {
		t.Fatalf("expected no exec for a refused name, got %v", envs.execs)
	}
}

func TestUploadSiteImageTooLarge(t *testing.T) {
	envs := &fakeContentEnvs{env: runningEnv()}
	svc, _, site := contentReadySite(t, envs)
	_, err := svc.UploadSiteImage(context.Background(), site.ProjectID, site.ID, sitedom.UploadSiteImageInput{
		Name:       "hero.jpg",
		ContentB64: "x",
		ContentLen: siteImageMaxBytes + 1,
	})
	if !errors.Is(err, sitedom.ErrSiteImageTooLarge) {
		t.Fatalf("expected ErrSiteImageTooLarge, got %v", err)
	}
}

func TestUpdateSiteImageMetadata(t *testing.T) {
	envs := &fakeContentEnvs{
		env: runningEnv(),
		responses: map[string]func(string) (string, int, error){
			"node /tmp/paca-site-content/images-meta.mjs": func(string) (string, int, error) {
				return `{"ok":true,"size":123,"entry":{"alt":"Hero","focalPoint":{"x":50,"y":30}}}`, 0, nil
			},
		},
	}
	svc, _, site := contentReadySite(t, envs)
	alt := "Hero"
	image, err := svc.UpdateSiteImageMetadata(context.Background(), site.ProjectID, site.ID, "hero.jpg", sitedom.SiteImageMetadataPatch{
		Alt:        &alt,
		FocalPoint: &sitedom.ImageFocalPoint{X: 50, Y: 30},
		Keys:       map[string]bool{"alt": true, "focalPoint": true},
	})
	if err != nil {
		t.Fatalf("UpdateSiteImageMetadata: %v", err)
	}
	if image.Alt == nil || *image.Alt != "Hero" || image.FocalPoint == nil || image.FocalPoint.X != 50 {
		t.Fatalf("unexpected metadata result: %+v", image)
	}
}

func TestUpdateSiteImageMetadataRefusesBadCrop(t *testing.T) {
	envs := &fakeContentEnvs{env: runningEnv()}
	svc, _, site := contentReadySite(t, envs)
	_, err := svc.UpdateSiteImageMetadata(context.Background(), site.ProjectID, site.ID, "hero.jpg", sitedom.SiteImageMetadataPatch{
		Crop: &sitedom.ImageCrop{X: 60, Y: 60, Width: 60, Height: 60},
		Keys: map[string]bool{"crop": true},
	})
	if !errors.Is(err, sitedom.ErrSiteImageMetadataInvalid) {
		t.Fatalf("expected ErrSiteImageMetadataInvalid, got %v", err)
	}
	if len(envs.execs) != 0 {
		t.Fatalf("expected no exec for a refused patch, got %v", envs.execs)
	}
}

func TestUpdateSiteImageMetadataNotFound(t *testing.T) {
	envs := &fakeContentEnvs{
		env: runningEnv(),
		responses: map[string]func(string) (string, int, error){
			"node /tmp/paca-site-content/images-meta.mjs": func(string) (string, int, error) {
				return `{"ok":false,"reason":"not-found"}`, 1, nil
			},
		},
	}
	svc, _, site := contentReadySite(t, envs)
	alt := "Hero"
	_, err := svc.UpdateSiteImageMetadata(context.Background(), site.ProjectID, site.ID, "ghost.jpg", sitedom.SiteImageMetadataPatch{
		Alt:  &alt,
		Keys: map[string]bool{"alt": true},
	})
	if !errors.Is(err, sitedom.ErrSiteImageNotFound) {
		t.Fatalf("expected ErrSiteImageNotFound, got %v", err)
	}
}

func TestGetSiteImageContent(t *testing.T) {
	envs := &fakeContentEnvs{
		env: runningEnv(),
		responses: map[string]func(string) (string, int, error){
			"node /tmp/paca-site-content/images-content.mjs": func(string) (string, int, error) {
				return `{"content":"aGVsbG8="}`, 0, nil
			},
		},
	}
	svc, _, site := contentReadySite(t, envs)
	content, err := svc.GetSiteImageContent(context.Background(), site.ProjectID, site.ID, "hero.jpg")
	if err != nil {
		t.Fatalf("GetSiteImageContent: %v", err)
	}
	if content != "aGVsbG8=" {
		t.Fatalf("unexpected content: %q", content)
	}
}

func TestGetSiteImageContentNotFound(t *testing.T) {
	envs := &fakeContentEnvs{
		env: runningEnv(),
		responses: map[string]func(string) (string, int, error){
			"node /tmp/paca-site-content/images-content.mjs": func(string) (string, int, error) {
				return `{"ok":false,"reason":"not-found"}`, 1, nil
			},
		},
	}
	svc, _, site := contentReadySite(t, envs)
	_, err := svc.GetSiteImageContent(context.Background(), site.ProjectID, site.ID, "ghost.jpg")
	if !errors.Is(err, sitedom.ErrSiteImageNotFound) {
		t.Fatalf("expected ErrSiteImageNotFound, got %v", err)
	}
}

func TestDeleteSiteImage(t *testing.T) {
	envs := &fakeContentEnvs{
		env: runningEnv(),
		responses: map[string]func(string) (string, int, error){
			"node /tmp/paca-site-content/images-delete.mjs": func(string) (string, int, error) {
				return `{"ok":true}`, 0, nil
			},
		},
	}
	svc, _, site := contentReadySite(t, envs)
	if err := svc.DeleteSiteImage(context.Background(), site.ProjectID, site.ID, "hero.jpg"); err != nil {
		t.Fatalf("DeleteSiteImage: %v", err)
	}
}

func TestDeleteSiteImageNotFound(t *testing.T) {
	envs := &fakeContentEnvs{
		env: runningEnv(),
		responses: map[string]func(string) (string, int, error){
			"node /tmp/paca-site-content/images-delete.mjs": func(string) (string, int, error) {
				return `{"ok":false,"reason":"not-found"}`, 1, nil
			},
		},
	}
	svc, _, site := contentReadySite(t, envs)
	err := svc.DeleteSiteImage(context.Background(), site.ProjectID, site.ID, "ghost.jpg")
	if !errors.Is(err, sitedom.ErrSiteImageNotFound) {
		t.Fatalf("expected ErrSiteImageNotFound, got %v", err)
	}
}
