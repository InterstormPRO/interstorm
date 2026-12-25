package sitesvc

// The exec argument's size ceiling (sites studio plan, stage 5).
//
// Every content operation sends the pipeline's whole script set as ONE argument
// of `bash -lc`. Linux caps a single argument at MAX_ARG_STRLEN (32 pages,
// 128 KiB) before it even looks at the total argv+env budget, so an embedded
// script that grows past the collective ceiling does not fail its own operation:
// it fails all of them, in the environment's exec, with "argument list too long".
// The scripts therefore travel gzipped, and these tests are what keep that true.

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"io"
	"strings"
	"testing"
)

func TestContentScriptLaunchFitsOneExecArgument(t *testing.T) {
	// The largest realistic launch: the kit pass carries its payload as an
	// argument too, so it is measured with one.
	payload := strings.Repeat("a", 4096)
	launch := contentScriptLaunch(siteProjectDirRoot+"/demo", "kit.mjs", payload)
	if len(launch) >= linuxMaxArgLength {
		t.Fatalf("launch is %d bytes, over the %d-byte single-argument ceiling — the "+
			"environment will refuse every content exec", len(launch), linuxMaxArgLength)
	}
	t.Logf("launch: %d of %d bytes used", len(launch), linuxMaxArgLength)
}

func TestContentScriptPayloadsRoundTrip(t *testing.T) {
	files := contentScriptFiles()
	payloads := contentScriptPayloads()
	if len(payloads) != len(files) {
		t.Fatalf("payload set has %d entries, script set has %d", len(payloads), len(files))
	}
	for name, want := range files {
		blob, ok := payloads[name]
		if !ok {
			t.Errorf("%s has no payload", name)
			continue
		}
		raw, err := base64.StdEncoding.DecodeString(blob)
		if err != nil {
			t.Errorf("%s: payload is not base64: %v", name, err)
			continue
		}
		got, err := gunzip(raw)
		if err != nil {
			t.Errorf("%s: payload is not gzip: %v", name, err)
			continue
		}
		if got != want {
			t.Errorf("%s: decoded payload differs from the embedded script (%d vs %d bytes)",
				name, len(got), len(want))
		}
	}
}

func TestContentScriptLaunchLaysEveryScriptThroughGunzip(t *testing.T) {
	launch := contentScriptLaunch(siteProjectDirRoot+"/demo", "pages.mjs")
	if !strings.Contains(launch, "command -v gunzip") {
		t.Error("launch must refuse to write anything when the environment has no gunzip")
	}
	for name := range contentScriptFiles() {
		if !strings.Contains(launch, " | base64 -d | gunzip > "+contentScriptsDir+"/"+name) {
			t.Errorf("launch does not write %s", name)
		}
	}
	if !strings.HasSuffix(launch, "node "+contentScriptsDir+"/pages.mjs") {
		t.Errorf("launch must end in the node invocation: %q", launch[len(launch)-80:])
	}
}

func gunzip(raw []byte) (string, error) {
	zr, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		return "", err
	}
	defer zr.Close()
	body, err := io.ReadAll(zr)
	return string(body), err
}
