package storage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"testing"
)

func TestCopyObjectStreamsPhysicalGetAndPut(t *testing.T) {
	want := bytes.Repeat([]byte("OggS-audio-data-"), (DefaultPartSize+123+15)/16)
	want = want[:DefaultPartSize+123]
	var mu sync.Mutex
	var methods []string
	var uploaded bytes.Buffer
	var contentType string
	var contentLength int64
	var uploadedParts int
	const uploadID = "copy-upload-id"

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		methods = append(methods, r.Method)
		mu.Unlock()
		if r.Header.Get("x-amz-copy-source") != "" {
			t.Error("CopyObject used a native server-side copy")
		}
		query := r.URL.Query()
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/test-bucket/source.ogg":
			w.Header().Set("Content-Type", "audio/ogg")
			w.Header().Set("Content-Length", fmt.Sprint(len(want)))
			_, _ = w.Write(want)
		case r.Method == http.MethodPost && r.URL.Path == "/test-bucket/destination.ogg" && query.Has("uploads"):
			contentType = r.Header.Get("Content-Type")
			w.Header().Set("Content-Type", "application/xml")
			_, _ = fmt.Fprintf(w, `<InitiateMultipartUploadResult><Bucket>test-bucket</Bucket><Key>destination.ogg</Key><UploadId>%s</UploadId></InitiateMultipartUploadResult>`, uploadID)
		case r.Method == http.MethodPut && r.URL.Path == "/test-bucket/destination.ogg" && query.Get("uploadId") == uploadID:
			contentLength = r.ContentLength
			data, err := io.ReadAll(r.Body)
			if err != nil {
				t.Errorf("read multipart body: %v", err)
			}
			uploaded.Write(data)
			uploadedParts++
			w.Header().Set("ETag", fmt.Sprintf(`"part-%d-etag"`, uploadedParts))
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodPost && r.URL.Path == "/test-bucket/destination.ogg" && query.Get("uploadId") == uploadID:
			w.Header().Set("Content-Type", "application/xml")
			_, _ = fmt.Fprint(w, `<CompleteMultipartUploadResult><Bucket>test-bucket</Bucket><Key>destination.ogg</Key><ETag>"destination-etag"</ETag></CompleteMultipartUploadResult>`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	client, err := NewS3Client(context.Background(), S3Config{
		Endpoint:        server.URL,
		Region:          "us-east-1",
		AccessKeyID:     "test-access-key",
		SecretAccessKey: "test-secret-key",
		UseSSL:          true,
		ForcePathStyle:  true,
	})
	if err != nil {
		t.Fatalf("NewS3Client: %v", err)
	}
	if err := client.CopyObject(context.Background(), "test-bucket", "source.ogg", "destination.ogg", "audio/ogg"); err != nil {
		t.Fatalf("CopyObject: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(methods) != 5 || methods[0] != http.MethodGet || methods[1] != http.MethodPost || methods[2] != http.MethodPut || methods[3] != http.MethodPut || methods[4] != http.MethodPost {
		t.Fatalf("requests = %v, want GET, initiate, two parts and complete", methods)
	}
	if !bytes.Equal(uploaded.Bytes(), want) {
		t.Fatalf("uploaded %d bytes, want %d identical bytes", uploaded.Len(), len(want))
	}
	if uploadedParts != 2 {
		t.Fatalf("uploaded parts = %d, want 2", uploadedParts)
	}
	if contentType != "audio/ogg" {
		t.Fatalf("content type = %q", contentType)
	}
	if contentLength != 123 {
		t.Fatalf("last part length = %d, want 123", contentLength)
	}
}

func TestCopyObjectRustFSIntegration(t *testing.T) {
	endpoint := os.Getenv("S3_TEST_ENDPOINT")
	bucket := os.Getenv("S3_TEST_BUCKET")
	sourceKey := os.Getenv("S3_TEST_COPY_SOURCE")
	if endpoint == "" || bucket == "" || sourceKey == "" {
		t.Skip("set S3_TEST_ENDPOINT, S3_TEST_BUCKET and S3_TEST_COPY_SOURCE to run")
	}
	client, err := NewS3Client(context.Background(), S3Config{
		Endpoint:        endpoint,
		Region:          "us-east-1",
		Bucket:          bucket,
		AccessKeyID:     os.Getenv("S3_TEST_ACCESS_KEY"),
		SecretAccessKey: os.Getenv("S3_TEST_SECRET_ACCESS_KEY"),
		ForcePathStyle:  true,
	})
	if err != nil {
		t.Fatalf("NewS3Client: %v", err)
	}
	destinationKey := fmt.Sprintf("%s.copy-test-%d", sourceKey, os.Getpid())
	t.Cleanup(func() { _ = client.DeleteObject(context.Background(), bucket, destinationKey) })

	if err := client.CopyObject(context.Background(), bucket, sourceKey, destinationKey, "audio/ogg"); err != nil {
		t.Fatalf("CopyObject: %v", err)
	}
	source, sourceSize, err := client.OpenObject(context.Background(), bucket, sourceKey)
	if err != nil {
		t.Fatalf("open source: %v", err)
	}
	sourceDigest := sha256.New()
	_, err = io.Copy(sourceDigest, source)
	_ = source.Close()
	if err != nil {
		t.Fatalf("hash source: %v", err)
	}
	destination, destinationSize, err := client.OpenObject(context.Background(), bucket, destinationKey)
	if err != nil {
		t.Fatalf("open destination: %v", err)
	}
	destinationDigest := sha256.New()
	_, err = io.Copy(destinationDigest, destination)
	_ = destination.Close()
	if err != nil {
		t.Fatalf("hash destination: %v", err)
	}
	if sourceSize != destinationSize || sourceSize <= 0 {
		t.Fatalf("source/destination sizes = %d/%d", sourceSize, destinationSize)
	}
	if !bytes.Equal(sourceDigest.Sum(nil), destinationDigest.Sum(nil)) {
		t.Fatal("source/destination streamed bytes differ")
	}
}
