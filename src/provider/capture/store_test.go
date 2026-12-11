package capture

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/artur-faizov/token-monitor/src/provider"
)

func TestStoreLatestWins(t *testing.T) {
	old := Root
	Root = t.TempDir()
	defer func() { Root = old }()

	dir := filepath.Join("work", "proj")
	if c, err := Load("opencode", dir); c != nil || err != nil {
		t.Fatalf("no capture yet: %v %v", c, err)
	}
	for i, model := range []string{"m1", "m2"} {
		c := &Capture{Time: int64(i + 1), Tool: "opencode", Version: "2.5.1", Provider: "gis", Model: model, Dir: dir,
			Format: FormatChat, Items: []provider.ContextItem{provider.TextItem("system", "x", "abcd")}}
		if err := Save(c); err != nil {
			t.Fatal(err)
		}
	}
	c, err := Load("opencode", dir+string(filepath.Separator))
	if err != nil || c == nil || c.Model != "m2" || len(c.Items) != 1 {
		t.Fatalf("latest capture: %+v %v", c, err)
	}
	if info := c.Info(); info.Model != "gis/m2" || info.Time != 2 || info.Version != "2.5.1" || info.Dir != dir {
		t.Fatalf("info %+v", info)
	}
	if c, _ := Load("other", dir); c != nil {
		t.Fatal("captures are per tool")
	}
	files, _ := filepath.Glob(filepath.Join(Root, "opencode", "*.json"))
	if len(files) != 1 {
		t.Fatalf("one file per tool and folder: %v", files)
	}
	os.WriteFile(files[0], []byte("{broken"), 0o644)
	if _, err := Load("opencode", dir); err == nil {
		t.Fatal("a broken file is an error")
	}
}
