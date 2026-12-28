package smallpen

import (
	"bytes"
	"errors"
	"image"
	"image/jpeg"
	"image/png"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func previewComponentRoot(t *testing.T, components map[string]string) *os.Root {
	t.Helper()
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "components"), 0700); err != nil {
		t.Fatal(err)
	}
	for name, src := range components {
		if err := os.WriteFile(filepath.Join(dir, "components", name+".html"), []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Close() })
	return root
}

func TestExpandPreviewNestedVariantsAndInstanceIsolation(t *testing.T) {
	const action = `<sp-component name="Action" props="Kind: Primary | Ghost; State: Idle | Hover">
	  <button class="flex w-fit px-3 bg-brand border border-brand"><span data-name="Label" class="type-body text-center text-text">初始</span></button>
	  <sp-variant when="Kind: Ghost; State: Hover" class="bg-accent border-accent"><span data-name="Label" class="text-on-accent">选中</span></sp-variant>
	  <sp-variant when="Kind: Ghost" class="bg-transparent"></sp-variant>
	</sp-component>`
	const row = `<sp-component name="Row" props="Mode: Normal | Open">
	<div data-name="Row"><sp-use component="Action" data-name="Apply" props="Kind: Ghost" class="hidden">
	  <span data-name="Label" class="text-warning"></span>
	</sp-use></div>
	<sp-variant when="Mode: Open"><sp-use data-name="Apply" props="State: Hover" class="shown"></sp-use></sp-variant>
	</sp-component>`
	root := previewComponentRoot(t, map[string]string{"Action": action, "Row": row})
	expanded, err := expandPreviewMarkup(root, row, true, map[string]string{"Mode": "Open"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`data-sp-component="Row"`, `data-sp-component="Action"`, `class="flex w-fit px-3 border bg-accent border-accent"`, `class="type-body text-center text-warning" data-name="Label">选中`} {
		if !strings.Contains(expanded, want) {
			t.Errorf("component missing %q in %s", want, expanded)
		}
	}
	page := `<html><body><sp-use component='Row' props='Mode: Open' data-name='A' data-click='next'><sp-use data-name='Apply' class='w-full p-[0px]'><span data-name='Label'>提交 &amp; 继续</span></sp-use></sp-use><sp-use component="Row" data-name="B" props="Mode: Unknown"/><p>结束</p></body></html>`
	got, err := expandPreviewMarkup(root, page, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`data-click="next"`, `data-name="A"`, `data-name="B"`, `class="flex border bg-accent border-accent w-full p-[0px]"`, `>提交 &amp; 继续</span>`, `>初始</span>`, `<p>结束</p></body></html>`} {
		if !strings.Contains(got, want) {
			t.Errorf("page missing %q in %s", want, got)
		}
	}
	if strings.Count(got, "hidden") != 1 || strings.Contains(got, "<sp-") || strings.Contains(got, "选中") {
		t.Fatal("instance leaked or template not fully expanded", got)
	}
}

func TestExpandPreviewRejectsUnsafeAndUnboundedInput(t *testing.T) {
	root := previewComponentRoot(t, map[string]string{
		"A":     `<sp-component name="A"><div><sp-use component="B"/></div></sp-component>`,
		"B":     `<sp-component name="B"><div><sp-use component="A"/></div></sp-component>`,
		"Large": `<sp-component name="Large"><div>` + strings.Repeat("a", 64<<10) + `</div></sp-component>`,
	})
	attrs := ""
	for i := 0; i <= maxPreviewAttrs; i++ {
		attrs += " x" + strconv.Itoa(i) + `=""`
	}
	for name, src := range map[string]string{
		"cycle":     `<sp-use component="A"/>`,
		"path":      `<sp-use component="..&#47;private"/>`,
		"backslash": `<sp-use component="..\private"/>`,
		"depth":     strings.Repeat("<div>", 100),
		"attrs":     "<div" + attrs + "></div>",
		"classes":   `<div class="` + strings.Repeat("x ", 1025) + `"></div>`,
		"output":    strings.Repeat(`<sp-use component="Large"/>`, 9),
		"source":    strings.Repeat("a", maxParseFileBytes+1),
	} {
		t.Run(name, func(t *testing.T) {
			got, err := expandPreviewMarkup(root, src, false, nil)
			if err == nil || got != "" || strings.Contains(err.Error(), root.Name()) {
				t.Fatalf("expected bounded error without partial data, got %d bytes, %v", len(got), err)
			}
		})
	}
	missing, err := expandPreviewMarkup(root, `<sp-use component="Unknown"><span>保留</span></sp-use>`, false, nil)
	if err != nil || !strings.Contains(missing, `data-sp-component="Unknown"`) || !strings.Contains(missing, "保留") {
		t.Fatal("lost fallback", err, missing)
	}
}

func TestExpandPreviewRejectsSymlink(t *testing.T) {
	root := previewComponentRoot(t, map[string]string{"Other": `<sp-component name="Other"><p>secret</p></sp-component>`})
	if err := os.Symlink("Other.html", filepath.Join(root.Name(), "components", "Link.html")); err != nil {
		t.Skip(err)
	}
	if got, err := expandPreviewMarkup(root, `<sp-use component="Link"/>`, false, nil); !errors.Is(err, ErrInvalidPath) || got != "" {
		t.Fatal(err, got)
	}
	if err := root.Rename("components", "private"); err != nil {
		t.Fatal(err)
	}
	if err := root.Symlink("private", "components"); err != nil {
		t.Fatal(err)
	}
	if got, err := expandPreviewMarkup(root, `<sp-use component="Other"/>`, false, nil); !errors.Is(err, ErrInvalidPath) || got != "" {
		t.Fatal("symlinked components directory must not be followed", err, got)
	}
}

func TestExpandPreviewOfflineImages(t *testing.T) {
	root := previewComponentRoot(t, nil)
	if err := root.MkdirAll("assets/previews", 0700); err != nil {
		t.Fatal(err)
	}
	var small, large, photo bytes.Buffer
	tile := image.NewGray(image.Rect(0, 0, 2, 2))
	if err := png.Encode(&small, tile); err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(&large, image.NewGray(image.Rect(0, 0, maxPreviewImageSide+1, 1))); err != nil {
		t.Fatal(err)
	}
	if err := jpeg.Encode(&photo, tile, nil); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{
		"tile.png": small.Bytes(), "photo.jpg": photo.Bytes(), "corrupt.png": small.Bytes()[:40],
		"large.png": large.Bytes(), "bad.jpg": small.Bytes(), "oversize.png": make([]byte, maxPreviewImageBytes+1),
	} {
		if err := root.WriteFile("assets/previews/"+name, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	render := func(src string) string {
		t.Helper()
		out, err := expandPreviewMarkup(root, src, false, nil)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	const tileHTML = `<img src="../../assets/previews/tile.png" srcset="other.png 2x" class="w-4 h-4" alt="图标">`
	out := render(tileHTML + `<img src="../assets/previews/photo.jpg" alt="照片">`)
	if !strings.Contains(out, `src="data:image/png;base64,`) || !strings.Contains(out, `src="data:image/jpeg;base64,`) || strings.Contains(out, "srcset") {
		t.Fatal("images not self-contained")
	}
	for _, src := range []string{"https://example.com/tile.png", "assets/previews/../tile.png", "assets/previews/not-found.png", "assets/previews/bad.jpg", "assets/previews/corrupt.png", "assets/previews/large.png", "assets/previews/oversize.png"} {
		out = render(`<img alt="A &amp; B &lt;x&gt;" class="w-4" src="` + src + `"><p>后续内容</p>`)
		if strings.Contains(out, "<img") || strings.Contains(out, src) || !strings.Contains(out, `class="w-4"`) || !strings.Contains(out, `>A &amp; B &lt;x&gt;</span><p>后续内容</p>`) {
			t.Fatalf("bad image fallback for %s: %.100s", src, out)
		}
	}
	if out = render(strings.Repeat(tileHTML, maxPreviewImages+1)); strings.Count(out, "<img") != maxPreviewImages || !strings.Contains(out, ">图标</span>") {
		t.Error("missing count fallback")
	}
	if out = render(tileHTML + strings.Repeat("a", MaxPreviewHTMLBytes-128)); !strings.Contains(out, ">图标</span>") {
		t.Error("image displaced remaining page text")
	}
	if err := root.Symlink("tile.png", "assets/previews/linked.png"); err != nil {
		t.Skip(err)
	}
	if strings.Contains(render(`<img src="assets/previews/linked.png">`), "<img") {
		t.Fatal("followed image symlink")
	}
	if err := root.Rename("assets/previews", "assets/moved"); err != nil {
		t.Fatal(err)
	}
	if err := root.Symlink("moved", "assets/previews"); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(render(tileHTML), "<img") {
		t.Fatal("followed directory symlink")
	}
}

func TestExpandPreviewRealAlva(t *testing.T) {
	root, err := os.OpenRoot("../../docs/design/alva/alva.smallpen")
	if errors.Is(err, os.ErrNotExist) {
		t.Skip("Alva design fixture not present")
	}
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	pages, components, largest := 0, 0, 0
	for _, dir := range []string{"components", "pages"} {
		err = fs.WalkDir(root.FS(), dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() || !strings.HasSuffix(path, ".html") {
				return nil
			}
			isComponent := dir == "components"
			out, err := RenderPreview("../../docs/design/alva", "alva.smallpen", path, PreviewOptions{Component: isComponent})
			if err != nil {
				t.Errorf("%s: %v", path, err)
				return nil
			}
			if len(out) == 0 || len(out) > MaxPreviewHTMLBytes || strings.Contains(out, "<sp-") {
				t.Errorf("%s: invalid markup (%d bytes)", path, len(out))
			}
			if isComponent {
				components++
			} else {
				pages++
			}
			largest = max(largest, len(out))
			if path == "components/Icon.html" && (!strings.Contains(out, `<svg`) || !strings.Contains(out, "lucide-plus")) {
				t.Error("missing embedded Icon SVG")
			}
			if path == "pages/工作台/59d 项目文件其他状态.html" && (!strings.Contains(out, `src="data:image/png;base64,iVBOR`) || strings.Contains(out, "../../assets/previews/")) {
				t.Error("missing embedded Alva icon")
			}
			if path == "pages/交互/46b 会话操作.html" && (!strings.Contains(out, `data-name="Routing"`) || !strings.Contains(out, ">路由与故障切换</p>") || strings.Contains(out, "添加目录")) {
				t.Error("MenuItem label override did not apply")
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("%d components, %d pages, largest markup %d bytes", components, pages, largest)
}

func TestExpandPreviewRealAlvaVariants(t *testing.T) {
	if _, err := os.Stat("../../docs/design/alva/alva.smallpen"); errors.Is(err, os.ErrNotExist) {
		t.Skip("Alva design fixture not present")
	}
	for _, tc := range []struct {
		component, key, value string
		contains, excludes    []string
	}{
		{"Button", "Kind", "Primary", []string{"bg-accent", "text-on-accent", ">创建任务</p>"}, []string{"text-danger", "border-transparent"}},
		{"Button", "Kind", "Danger", []string{"bg-transparent", "text-danger", ">创建任务</p>"}, []string{"bg-accent", "text-on-accent"}},
		{"Switch", "State", "Off", []string{"hidden", "bg-secondary", "bg-subtle"}, []string{"bg-on-accent", "bg-accent"}},
		{"Switch", "State", "On", []string{"bg-on-accent", "bg-accent"}, []string{"hidden", "bg-secondary", "bg-subtle"}},
		{"Icon", "Name", "Check", []string{`<svg`, `class="lucide lucide-check"`, `width="1em"`, `height="1em"`, `<path d="M20 6 9 17l-5-5"`}, []string{"lucide-plus", "\ue003"}},
		{"Icon", "Name", "PanelLeft", []string{"flip-x", "lucide-panel-right"}, []string{"lucide-plus"}},
	} {
		t.Run(tc.component+"/"+tc.value, func(t *testing.T) {
			out, err := RenderPreview("../../docs/design/alva", "alva.smallpen", "components/"+tc.component+".html", PreviewOptions{Component: true, Props: map[string]string{tc.key: tc.value}})
			if err != nil {
				t.Fatal(err)
			}
			_, body, ok := strings.Cut(out, "<body")
			if !ok {
				t.Fatal("no body")
			}
			for _, want := range tc.contains {
				if !strings.Contains(body, want) {
					t.Fatalf("missing %q in %s", want, body)
				}
			}
			for _, unexpected := range tc.excludes {
				if strings.Contains(body, unexpected) {
					t.Fatalf("unexpected %q in %s", unexpected, body)
				}
			}
		})
	}
}
