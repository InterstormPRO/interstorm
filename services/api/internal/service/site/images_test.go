package sitesvc

// The image library's service half (slice J): name validation, the upload, the
// metadata patch and the delete — all against the fake exec and the fake upload.

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	imagegendom "github.com/InterstormPRO/interstorm/services/api/internal/domain/imagegen"
	sitedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/site"
)

// fakeImageGenerator is the slice K seam's test double: it records the input
// and answers with fixed bytes (or a stored error).
type fakeImageGenerator struct {
	in  imagegendom.GenerateInput
	img *imagegendom.GeneratedImage
	err error
}

func (f *fakeImageGenerator) Generate(_ context.Context, in imagegendom.GenerateInput) (*imagegendom.GeneratedImage, error) {
	f.in = in
	if f.err != nil {
		return nil, f.err
	}
	return f.img, nil
}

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

func TestUploadSiteImageUploadsOnceAndWrites(t *testing.T) {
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
	// The picture travels as one uploaded staging file and the script runs once:
	// no exec carries its bytes.
	copies := envs.copySnapshot()
	if len(copies) != 1 {
		t.Fatalf("uploads = %d, want 1", len(copies))
	}
	if copies[0].dest != envScratchDir {
		t.Fatalf("upload destination = %q, want %q", copies[0].dest, envScratchDir)
	}
	staged, ok := copies[0].files[siteImageStagingName]
	if !ok {
		t.Fatalf("upload members = %v, want %s", memberNames(copies[0].files), siteImageStagingName)
	}
	raw, err := base64.StdEncoding.DecodeString(string(staged))
	if err != nil || string(raw) != "abc" {
		t.Fatalf("staged bytes = %q, %v", staged, err)
	}
	writes := 0
	for _, script := range envs.snapshot() {
		if strings.Contains(script, "node "+contentScriptsDir+"/images-write.mjs") {
			writes++
		}
		if strings.Contains(script, siteImageStagingName) {
			t.Fatalf("the payload must not ride an exec argument: %q", script)
		}
	}
	if writes != 1 {
		t.Fatalf("write execs = %d, want 1", writes)
	}
}

// A whole megabyte of picture used to be ~16 sequential exec round trips. It is now
// one upload, and the size of the payload does not change the number of calls — the
// property the import and the duplicate rely on too.
func TestUploadSiteImageLargePictureIsStillOneUpload(t *testing.T) {
	envs := &fakeContentEnvs{
		env: runningEnv(),
		responses: map[string]func(string) (string, int, error){
			"node /tmp/paca-site-content/images-write.mjs": func(string) (string, int, error) {
				return `{"ok":true,"name":"hero.jpg","size":2097152}`, 0, nil
			},
		},
	}
	svc, _, site := contentReadySite(t, envs)
	raw := bytes.Repeat([]byte("p"), 2<<20)
	if _, err := svc.UploadSiteImage(context.Background(), site.ProjectID, site.ID, sitedom.UploadSiteImageInput{
		Name:       "hero.jpg",
		ContentB64: base64.StdEncoding.EncodeToString(raw),
		ContentLen: int64(len(raw)),
	}); err != nil {
		t.Fatalf("UploadSiteImage: %v", err)
	}
	if got := envs.copyTotal(); got != 1 {
		t.Fatalf("uploads = %d, want 1", got)
	}
	if got := envs.pipelineTotal(); got != 1 {
		t.Fatalf("execs = %d, want only the write script", got)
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

// TestGenerateSiteImage proves the AI entry (slice K) shares the upload's landing
// path: the prompt rides the provider seam, the returned bytes go in as one
// uploaded staging file, and the library answers with the written entry.
func TestGenerateSiteImage(t *testing.T) {
	envs := &fakeContentEnvs{
		env: runningEnv(),
		responses: map[string]func(string) (string, int, error){
			"node /tmp/paca-site-content/images-write.mjs": func(string) (string, int, error) {
				return `{"ok":true,"name":"hero.png","size":3}`, 0, nil
			},
		},
	}
	svc, _, site := contentReadySite(t, envs)
	gen := &fakeImageGenerator{img: &imagegendom.GeneratedImage{Data: []byte("abc"), Extension: "png"}}
	svc.WithImageGen(gen)
	image, err := svc.GenerateSiteImage(context.Background(), site.ProjectID, site.ID, sitedom.GenerateSiteImageInput{
		Prompt: "a hero shot",
		Size:   "1024x1024",
	})
	if err != nil {
		t.Fatalf("GenerateSiteImage: %v", err)
	}
	if gen.in.Prompt != "a hero shot" || gen.in.Size != "1024x1024" {
		t.Fatalf("generator received %+v", gen.in)
	}
	if image.Name != "hero.png" || image.URL != "/images/hero.png" || image.Size != 3 {
		t.Fatalf("unexpected generated image: %+v", image)
	}
	copies := envs.copySnapshot()
	if len(copies) != 1 {
		t.Fatalf("uploads = %d, want 1", len(copies))
	}
	if _, ok := copies[0].files[siteImageStagingName]; !ok {
		t.Fatalf("the generated bytes must arrive in the staging upload: %v", memberNames(copies[0].files))
	}
	if got := envs.pipelineTotal(); got != 1 {
		t.Fatalf("execs = %d, want only the write script", got)
	}
}

// TestGenerateSiteImageUnavailable covers both halves of "no provider": the
// service wired without the seam, and a seam that reports the instance has
// none configured — neither may touch the environment.
func TestGenerateSiteImageUnavailable(t *testing.T) {
	envs := &fakeContentEnvs{env: runningEnv()}
	svc, _, site := contentReadySite(t, envs)
	_, err := svc.GenerateSiteImage(context.Background(), site.ProjectID, site.ID, sitedom.GenerateSiteImageInput{Prompt: "x"})
	if !errors.Is(err, sitedom.ErrSiteImageGenUnavailable) {
		t.Fatalf("expected ErrSiteImageGenUnavailable, got %v", err)
	}
	svc.WithImageGen(&fakeImageGenerator{err: imagegendom.ErrNotConfigured})
	_, err = svc.GenerateSiteImage(context.Background(), site.ProjectID, site.ID, sitedom.GenerateSiteImageInput{Prompt: "x"})
	if !errors.Is(err, sitedom.ErrSiteImageGenUnavailable) {
		t.Fatalf("expected the provider's refusal to map to ErrSiteImageGenUnavailable, got %v", err)
	}
	if got := envs.pipelineExecs(); len(got) != 0 {
		t.Fatalf("expected no exec when generation is unavailable, got %v", got)
	}
}

// TestGenerateSiteImageProviderFailure keeps the two failure answers apart:
// a configured provider that fails lands on ErrSiteImageGenFailed.
func TestGenerateSiteImageProviderFailure(t *testing.T) {
	envs := &fakeContentEnvs{env: runningEnv()}
	svc, _, site := contentReadySite(t, envs)
	svc.WithImageGen(&fakeImageGenerator{err: errors.New("provider unreachable")})
	_, err := svc.GenerateSiteImage(context.Background(), site.ProjectID, site.ID, sitedom.GenerateSiteImageInput{Prompt: "x"})
	if !errors.Is(err, sitedom.ErrSiteImageGenFailed) {
		t.Fatalf("expected ErrSiteImageGenFailed, got %v", err)
	}
}

func TestGeneratedImageName(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	if name, err := generatedImageName("", "png", now); err != nil || name != "generated-20260102-030405.png" {
		t.Fatalf("default name = %q, %v", name, err)
	}
	if name, err := generatedImageName("hero", ".jpeg", now); err != nil || name != "hero.jpeg" {
		t.Fatalf("extension-less name = %q, %v", name, err)
	}
	if name, err := generatedImageName("logo.svg", "png", now); err != nil || name != "logo.svg" {
		t.Fatalf("explicit name wins = %q, %v", name, err)
	}
	// A sniffed type outside the whitelist lands as .png.
	if name, err := generatedImageName("", "bmp", now); err != nil || !strings.HasSuffix(name, ".png") {
		t.Fatalf("unknown type = %q, %v", name, err)
	}
	if _, err := generatedImageName("../evil", "png", now); !errors.Is(err, sitedom.ErrSiteImageInvalid) {
		t.Fatalf("expected the name validation to guard the generated name, got %v", err)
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

// -------------------------------------------------------------------------
// Library listing cache (stale-while-revalidate)
// -------------------------------------------------------------------------

// imagesDumpJSON is what images-list.mjs answers for the named files.
func imagesDumpJSON(names ...string) string {
	list := make([]map[string]any, 0, len(names))
	for _, n := range names {
		list = append(list, map[string]any{"name": n, "url": "/images/" + n, "size": 1})
	}
	out, _ := json.Marshal(map[string]any{"images": list})
	return string(out)
}

// cacheListEnvs answers the listing script with the given files.
func cacheListEnvs(names ...string) *fakeContentEnvs {
	marker := "node " + contentScriptsDir + "/images-list.mjs"
	return &fakeContentEnvs{
		env: runningEnv(),
		responses: map[string]func(string) (string, int, error){
			marker: func(string) (string, int, error) {
				return imagesDumpJSON(names...), 0, nil
			},
		},
	}
}

// A young listing already describes the library, so the read is answered from the
// row: no HTTP hop to the runner, no container exec, no directory walk.
func TestListSiteImagesFreshCacheSkipsTheEnvironment(t *testing.T) {
	envs := cacheListEnvs("hero.jpg")
	svc, repo, site := contentReadySite(t, envs)
	if err := repo.PutSiteImagesCache(context.Background(), site.ID, &sitedom.SiteImagesDump{
		Images:   []sitedom.SiteImage{{Name: "keep.png", URL: "/images/keep.png", Size: 7}},
		DumpedAt: timeNow(),
	}); err != nil {
		t.Fatal(err)
	}

	images, err := svc.ListSiteImages(context.Background(), site.ProjectID, site.ID)
	if err != nil {
		t.Fatalf("ListSiteImages: %v", err)
	}
	if len(images) != 1 || images[0].Name != "keep.png" {
		t.Fatalf("a fresh cache must be the answer, got %+v", images)
	}
	if got := envs.execTotal(); got != 0 {
		t.Fatalf("a fresh cache must not exec, got %d", got)
	}
}

// An older listing is still the fastest correct-enough answer: it is served
// immediately and re-walked behind the response, so opening the library never
// waits for an exec the user did not ask for.
func TestListSiteImagesServesStaleCacheAndRelistsBehind(t *testing.T) {
	envs := cacheListEnvs("hero.jpg", "logo.png")
	svc, repo, site := contentReadySite(t, envs)
	if err := repo.PutSiteImagesCache(context.Background(), site.ID, &sitedom.SiteImagesDump{
		Images:   []sitedom.SiteImage{{Name: "keep.png", URL: "/images/keep.png", Size: 7}},
		DumpedAt: timeNow(),
	}); err != nil {
		t.Fatal(err)
	}
	svc.now = func() time.Time { return timeNow().Add(siteImagesCacheTTL + time.Minute) }

	images, err := svc.ListSiteImages(context.Background(), site.ProjectID, site.ID)
	if err != nil {
		t.Fatalf("ListSiteImages: %v", err)
	}
	if len(images) != 1 || images[0].Name != "keep.png" {
		t.Fatalf("a stale listing must be served as it is, got %+v", images)
	}
	envs.waitExecs(t, "images-list.mjs", 1)
	deadline := time.Now().Add(2 * time.Second)
	for {
		fresh, err := repo.GetSiteImagesCache(context.Background(), site.ID)
		if err == nil && len(fresh.Images) == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the background listing never rewrote the cache")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// A library nobody listed yet has nothing to serve, so this one read pays for the
// walk — and the next one does not.
func TestListSiteImagesMissWalksOnceAndCaches(t *testing.T) {
	envs := cacheListEnvs("hero.jpg")
	svc, repo, site := contentReadySite(t, envs)

	images, err := svc.ListSiteImages(context.Background(), site.ProjectID, site.ID)
	if err != nil {
		t.Fatalf("ListSiteImages: %v", err)
	}
	if len(images) != 1 || images[0].Name != "hero.jpg" {
		t.Fatalf("unexpected listing: %+v", images)
	}
	cached, err := repo.GetSiteImagesCache(context.Background(), site.ID)
	if err != nil {
		t.Fatalf("the walk must leave a cache row: %v", err)
	}
	if len(cached.Images) != 1 || cached.Images[0].Name != "hero.jpg" {
		t.Fatalf("cached listing = %+v", cached.Images)
	}
	// The second read answers from the row.
	if _, err := svc.ListSiteImages(context.Background(), site.ProjectID, site.ID); err != nil {
		t.Fatalf("ListSiteImages: %v", err)
	}
	if got := envs.pipelineTotal(); got != 1 {
		t.Fatalf("expected one walk for two reads, got %d", got)
	}
}

// Every write into the library drops the row rather than rewriting it: the
// environment is the source of truth, and a listing that survived an upload is how
// a library starts hiding the picture the user just added.
func TestImageMutationsDropTheCache(t *testing.T) {
	type mutation struct {
		name  string
		mark  string
		reply string
		run   func(t *testing.T, svc *Service, site *sitedom.Site)
	}
	mutations := []mutation{
		{
			name:  "upload",
			mark:  "images-write.mjs",
			reply: `{"ok":true,"name":"hero.jpg","size":3}`,
			run: func(t *testing.T, svc *Service, site *sitedom.Site) {
				t.Helper()
				_, err := svc.UploadSiteImage(context.Background(), site.ProjectID, site.ID, sitedom.UploadSiteImageInput{
					Name:       "hero.jpg",
					ContentB64: base64.StdEncoding.EncodeToString([]byte("abc")),
					ContentLen: 3,
				})
				if err != nil {
					t.Fatalf("UploadSiteImage: %v", err)
				}
			},
		},
		{
			name:  "metadata",
			mark:  "images-meta.mjs",
			reply: `{"ok":true,"size":3,"entry":{"alt":"Hero"}}`,
			run: func(t *testing.T, svc *Service, site *sitedom.Site) {
				t.Helper()
				alt := "Hero"
				_, err := svc.UpdateSiteImageMetadata(context.Background(), site.ProjectID, site.ID, "hero.jpg", sitedom.SiteImageMetadataPatch{
					Alt:  &alt,
					Keys: map[string]bool{"alt": true},
				})
				if err != nil {
					t.Fatalf("UpdateSiteImageMetadata: %v", err)
				}
			},
		},
		{
			name:  "delete",
			mark:  "images-delete.mjs",
			reply: `{"ok":true}`,
			run: func(t *testing.T, svc *Service, site *sitedom.Site) {
				t.Helper()
				if err := svc.DeleteSiteImage(context.Background(), site.ProjectID, site.ID, "hero.jpg"); err != nil {
					t.Fatalf("DeleteSiteImage: %v", err)
				}
			},
		},
	}
	for _, m := range mutations {
		envs := &fakeContentEnvs{
			env: runningEnv(),
			responses: map[string]func(string) (string, int, error){
				m.mark: func(string) (string, int, error) { return m.reply, 0, nil },
			},
		}
		svc, repo, site := contentReadySite(t, envs)
		if err := repo.PutSiteImagesCache(context.Background(), site.ID, &sitedom.SiteImagesDump{
			Images:   []sitedom.SiteImage{{Name: "keep.png", URL: "/images/keep.png"}},
			DumpedAt: timeNow(),
		}); err != nil {
			t.Fatal(err)
		}
		m.run(t, svc, site)
		if !repo.imagesCacheGone(site.ID) {
			t.Errorf("%s: the cached listing survived the mutation", m.name)
		}
	}
}

// A mutation that the environment refused must leave the cache alone — the
// library did not change, so the listing is still exactly right.
func TestFailedImageMutationKeepsTheCache(t *testing.T) {
	envs := &fakeContentEnvs{
		env: runningEnv(),
		responses: map[string]func(string) (string, int, error){
			"images-delete.mjs": func(string) (string, int, error) {
				return `{"ok":false,"reason":"not-found"}`, 1, nil
			},
		},
	}
	svc, repo, site := contentReadySite(t, envs)
	if err := repo.PutSiteImagesCache(context.Background(), site.ID, &sitedom.SiteImagesDump{
		Images:   []sitedom.SiteImage{{Name: "keep.png", URL: "/images/keep.png"}},
		DumpedAt: timeNow(),
	}); err != nil {
		t.Fatal(err)
	}
	if err := svc.DeleteSiteImage(context.Background(), site.ProjectID, site.ID, "ghost.jpg"); !errors.Is(err, sitedom.ErrSiteImageNotFound) {
		t.Fatalf("expected ErrSiteImageNotFound, got %v", err)
	}
	if repo.imagesCacheGone(site.ID) {
		t.Fatal("a refused delete dropped a still-correct listing")
	}
}
