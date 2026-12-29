package claudetui

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRejectedImageBatchIsRemoved(t *testing.T) {
	s := new(shim)
	path, err := s.writeImage("base64", "image/png", "YQ==")
	if err != nil {
		t.Fatal(err)
	}
	defer s.dropImages()
	if fi, err := os.Stat(path); err != nil || fi.Mode().Perm()&0077 != 0 && filepath.Separator == '/' {
		t.Fatalf("image permissions %v %v", fi, err)
	}
	_, err = s.userPieces([]byte(`[{"type":"image","source":{"type":"base64","media_type":"image/png","data":"YQ=="}},{"type":"image","source":{"type":"base64","data":"!"}}]`))
	if err == nil {
		t.Fatal("invalid image accepted")
	}
	if _, err = os.Stat(filepath.Dir(path)); !os.IsNotExist(err) {
		t.Fatalf("image directory survived: %v", err)
	}
}
