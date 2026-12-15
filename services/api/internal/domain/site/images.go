package sitedom

// Site image library (slice J — the cherry-pick of astroadmin's image
// library). The library is the site's public/images directory inside its
// workspace: uploaded files land there (served by Astro at /images/<name>)
// and their details live in a .metadata.json beside them, keyed by filename
// — the same data shape astroadmin keeps (alt, focal point, crop), with the
// crop/focal point stored only: applying them at render time is the site's
// (or the agent's) job, never a silent rewrite of the uploaded file.

// ImageFocalPoint is a focal point as percentages of the image (0..100 on
// both axes) — where a crop should keep the subject.
type ImageFocalPoint struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

// ImageCrop is a crop rectangle as percentages of the original image: an
// offset (x, y) and a size (width, height), all inside 0..100.
type ImageCrop struct {
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

// SiteImage is one library entry as the listing script reports it: the
// filename, its site URL, the size on disk and the stored details (each
// nil when the image carries none).
type SiteImage struct {
	Name       string           `json:"name"`
	URL        string           `json:"url"`
	Size       int64            `json:"size"`
	Alt        *string          `json:"alt,omitempty"`
	FocalPoint *ImageFocalPoint `json:"focalPoint,omitempty"`
	Crop       *ImageCrop       `json:"crop,omitempty"`
}

// UploadSiteImageInput carries one upload: the filename (validated against
// the library's extension whitelist and a bare-name shape) and the base64
// content. The service refuses an oversized image before any byte travels
// into the environment.
type UploadSiteImageInput struct {
	Name       string
	ContentB64 string
	ContentLen int64
	CreatedBy  *string
}

// SiteImageMetadataPatch is one metadata update: only the keys the client
// set travel, each of them nulled when the value is nil (clearing alt, the
// focal point or the crop). The service validates the shapes before the
// patch reaches the environment.
type SiteImageMetadataPatch struct {
	Alt        *string
	FocalPoint *ImageFocalPoint
	Crop       *ImageCrop
	// Keys records which keys the patch carries (alt, focalPoint, crop) —
	// an absent key is left untouched, a present one is written or nulled.
	Keys map[string]bool
}
