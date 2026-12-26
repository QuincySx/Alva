package smallpen

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// InitStarter creates a minimal valid <name>.smallpen starter design package
// inside root for empty workspaces. It refuses to overwrite an existing package.
func InitStarter(root, name string) (PackageSummary, error) {
	absRoot, err := cleanRoot(root)
	if err != nil {
		return PackageSummary{}, err
	}
	cleanName := sanitizePackageName(name)
	pkgDirName := cleanName + ".smallpen"
	pkgDir, err := confineJoin(absRoot, pkgDirName)
	if err != nil {
		return PackageSummary{}, err
	}
	if _, err := os.Stat(pkgDir); err == nil {
		return PackageSummary{}, fmt.Errorf("smallpen package already exists: %s", pkgDirName)
	}
	pkgID := newPackageID()
	files := map[string]string{
		"index.html": fmt.Sprintf(`<!doctype html>
<html data-appearance="light" data-viewport="desktop">
<head>
  <meta charset="utf-8">
  <title>%s</title>
  <meta name="smallpen:package-id" content="%s">
</head>
<body></body>
</html>
`, cleanName, pkgID),
		"tokens.css": `:root {
  --color-canvas: #ECEFF5;
  --color-surface: #FFFFFF;
  --color-subtle: #F5F6F8;
  --color-text: #272A34;
  --color-secondary: #525D7D;
  --color-border: #E2E5EB;
  --color-accent: #4D5CCE;
  --color-success: #32704F;
  --color-warning: #856029;
  --color-danger: #AC4050;
  --spacing-2: 8px;
  --spacing-3: 12px;
  --spacing-4: 16px;
  --radius-ctrl: 8px;
  --radius-pane: 14px;
  --text-caption: 11px;
  --text-body: 13px;
  --text-heading: 20px;
}
:root[data-appearance="dark"] {
  --color-canvas: #111420;
  --color-surface: #1C1F26;
  --color-subtle: #252932;
  --color-text: #EAECF3;
  --color-secondary: #B0B9CE;
  --color-border: #303640;
  --color-accent: #BAC2FF;
  --color-success: #A0CDB3;
  --color-warning: #E4C596;
  --color-danger: #E6A6B2;
}
`,
		"components/Button.html": `<sp-component name="Button" props="Kind: Primary | Secondary | Ghost; State: Default | Hover | Disabled">
  <div data-name="Button" class="flex flex-row h-8 items-center justify-center px-3 rounded-ctrl bg-accent">
    <p data-name="Label" class="type-body text-surface">确认</p>
  </div>
  <sp-variant when="Kind: Secondary; State: Default" class="bg-subtle border border-border"></sp-variant>
  <sp-variant when="Kind: Ghost; State: Default" class="bg-transparent"></sp-variant>
  <sp-variant when="State: Disabled" class="opacity-disabled"></sp-variant>
</sp-component>
`,
		"components/Card.html": `<sp-component name="Card" props="Density: Comfortable | Compact">
  <div data-name="Card" class="flex flex-col p-4 gap-3 rounded-pane bg-surface border border-border">
    <p data-name="Title" class="type-heading text-text">卡片标题</p>
    <p data-name="Body" class="type-body text-secondary">卡片正文内容</p>
  </div>
  <sp-variant when="Density: Compact" class="p-3 gap-2"></sp-variant>
</sp-component>
`,
		filepath.Join("pages", "核心", "01 首页.html"): `<!doctype html>
<html>
<head>
  <meta charset="utf-8">
  <title>核心 / 01 首页</title>
  <link rel="stylesheet" href="../../tokens.css">
</head>
<body data-canvas="01 产品界面" data-flow="主流程" class="flex flex-col gap-4 p-4 bg-canvas">
  <div data-name="Header" class="flex flex-row items-center justify-between">
    <p data-name="Title" class="type-heading text-text">产品首页</p>
    <sp-use component="Button" data-name="PrimaryAction" props="Kind: Primary; State: Default" data-click="核心/02 详情"></sp-use>
  </div>
  <sp-use component="Card" data-name="OverviewCard" props="Density: Comfortable"></sp-use>
</body>
</html>
`,
	}
	for rel, content := range files {
		dest := filepath.Join(pkgDir, rel)
		if err := atomicWriteFile(dest, []byte(content), 0o644); err != nil {
			return PackageSummary{}, err
		}
	}
	return summarizePackage(absRoot, pkgDir)
}

func sanitizePackageName(name string) string {
	s := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(name), ".smallpen"))
	if s == "" {
		return "design"
	}
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			b.WriteRune(r)
		case r == ' ':
			b.WriteByte('-')
		}
	}
	out := strings.Trim(b.String(), "-_")
	if out == "" {
		return "design"
	}
	return out
}

func newPackageID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err == nil {
		return "pkg_" + hex.EncodeToString(b[:])
	}
	return "pkg_starter"
}

// ValidatePackageName checks that a starter package name is safe.
func ValidatePackageName(name string) error {
	if strings.ContainsAny(name, `/\`) || strings.Contains(name, "..") {
		return errors.New("invalid package name")
	}
	return nil
}
