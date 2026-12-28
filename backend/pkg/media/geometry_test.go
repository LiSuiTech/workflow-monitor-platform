package media

import (
	"strings"
	"testing"
)

func TestLetterboxPreservesAspectAndPublishesGeometry(t *testing.T) {
	cfg := testConfig()
	cfg.SourceWidth, cfg.SourceHeight = 1440, 1080
	cfg.Width, cfg.Height = 1920, 1080
	g := cfg.Geometry()
	if g.DisplayMode != DisplayLetterbox || g.ContentWidth != 1440 || g.ContentHeight != 1080 || g.OffsetX != 240 || g.OffsetY != 0 {
		t.Fatalf("unexpected letterbox geometry: %+v", g)
	}
	if g.ScaleX != 1 || g.ScaleY != 1 {
		t.Fatalf("unexpected scale: %+v", g)
	}
	args := strings.Join(cfg.Args(), " ")
	if !strings.Contains(args, "scale=1440:1080:flags=bicubic,pad=1920:1080:240:0:color=black,setsar=1") {
		t.Fatalf("letterbox filter missing: %s", args)
	}
}

func TestCropPublishesNegativeContentOffset(t *testing.T) {
	cfg := testConfig()
	cfg.SourceWidth, cfg.SourceHeight = 1440, 1080
	cfg.Width, cfg.Height = 1920, 1080
	cfg.DisplayMode = DisplayCrop
	g := cfg.Geometry()
	if g.ContentWidth != 1920 || g.ContentHeight != 1440 || g.OffsetX != 0 || g.OffsetY != -180 {
		t.Fatalf("unexpected crop geometry: %+v", g)
	}
	args := strings.Join(cfg.Args(), " ")
	if !strings.Contains(args, "scale=1920:1440:flags=bicubic,crop=1920:1080:0:180,setsar=1") {
		t.Fatalf("crop filter missing: %s", args)
	}
}

func TestDefaultDecodeDoesNotStretch(t *testing.T) {
	cfg := testConfig()
	cfg.SourceWidth, cfg.SourceHeight = 4, 3
	cfg.Width, cfg.Height = 16, 9
	g := cfg.Geometry()
	if g.DisplayMode != DisplayLetterbox || g.ContentWidth != 12 || g.ContentHeight != 9 || g.OffsetX != 2 {
		t.Fatalf("4:3 source was not letterboxed: %+v", g)
	}
	if err := g.Validate(); err != nil {
		t.Fatal(err)
	}
}
