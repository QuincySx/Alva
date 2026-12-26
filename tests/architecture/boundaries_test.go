package architecture_test

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"testing"
)

const (
	module            = "github.com/QuincySx/Alva/"
	commandRoot       = "cmd"
	directDesktopRoot = "apps/direct/desktop"
	hubDesktopRoot    = "apps/hub/desktop"
	sharedChatRoot    = "apps/ui/chat"
	sharedModulesRoot = "apps/ui/modules"
	sharedKitRoot     = "apps/ui/kit"
)

func goRoot() string {
	_, source, _, _ := runtime.Caller(0)
	return filepath.Dir(filepath.Dir(filepath.Dir(source)))
}

func skipSourceDirectory(root, dir string) bool {
	if dir == root {
		return false
	}
	switch filepath.Base(dir) {
	case ".git", ".mygo", "build", "vendor":
		return true
	}
	return dir == filepath.Join(root, ".claude", "worktrees")
}

func desktopPackage(name string) bool {
	return under(name, directDesktopRoot) || under(name, hubDesktopRoot) || under(name, sharedChatRoot) || under(name, sharedModulesRoot) || under(name, sharedKitRoot)
}

type importGraph map[string][]string

func TestSourceDependencyBoundaries(t *testing.T) {
	root := goRoot()
	graph := make(importGraph)
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if skipSourceDirectory(root, path) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		rel, err := filepath.Rel(root, filepath.Dir(path))
		if err != nil {
			return err
		}
		name := filepath.ToSlash(rel)
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		for _, declaration := range file.Imports {
			value, err := strconv.Unquote(declaration.Path.Value)
			if err != nil {
				return err
			}
			graph[name] = append(graph[name], value)
		}
		if _, ok := graph[name]; !ok {
			graph[name] = nil
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, required := range []string{"sdk/llm/wire", "sdk/kernel/bus", "sdk/kernel/abi", "sdk/kernel/core", "sdk/agent/abi", "sdk/agent/core", "sdk/sandbox/abi", "integration/engine", "apps/hub"} {
		if _, found := graph[required]; !found {
			t.Errorf("required independent layer %s has no source", required)
		}
	}
	for _, err := range validate(graph) {
		t.Error(err)
	}
}

func validate(graph importGraph) []error {
	var failures []error
	var roots []string
	for name := range graph {
		roots = append(roots, name)
	}
	sort.Strings(roots)
	for _, root := range roots {
		visited := map[string]bool{root: true}
		var walk func(string, []string)
		walk = func(current string, path []string) {
			for _, imported := range graph[current] {
				dependency := strings.TrimPrefix(imported, module)
				next := append(append([]string(nil), path...), dependency)
				if under(dependency, "github.com/QuantumNous/new-api/relaykit") {
					failures = append(failures, fmt.Errorf("%s: retired RelayKit dependency must not re-enter the Go implementation", strings.Join(next, " -> ")))
				}
				if under(dependency, "integration/llm/codec/internal/magpie") && !under(current, "integration/llm/codec") {
					failures = append(failures, fmt.Errorf("%s: absorbed Magpie IR is private to codec", strings.Join(next, " -> ")))
				}
				// Standalone relay and its server package must never transitively depend on
				// Hub, projectfiles, SDK, harness, terminals, herdr, or SQLite.
				if (under(root, "cmd/alva-relay") || under(root, "apps/relay/server")) &&
					(under(dependency, "apps/hub") || under(dependency, "apps/projectfiles") ||
						under(dependency, "sdk") || under(dependency, "harness") ||
						under(dependency, "platform/system/ghosttyvt") || under(dependency, "platform/system/localpty") ||
						under(dependency, "integration/protocol/herdr") ||
						strings.Contains(strings.ToLower(dependency), "sqlite")) {
					failures = append(failures, fmt.Errorf("%s: standalone relay cannot transitively import %s", strings.Join(next, " -> "), dependency))
				}
				// Standalone plugin-exec broker must never pull bootstrap, harness, or workbench.
				if under(root, "cmd/alva-plugin-exec") &&
					(under(dependency, "apps/hub/bootstrap") || under(dependency, "harness") || under(dependency, "apps/hub/workbench")) {
					failures = append(failures, fmt.Errorf("%s: standalone plugin-exec cannot transitively import %s", strings.Join(next, " -> "), dependency))
				}
				// Standalone terminal TUI must never pull bootstrap, harness, SDK, or SQLite.
				if under(root, "cmd/alva-tui") &&
					(under(dependency, "apps/hub/bootstrap") || under(dependency, "harness") || under(dependency, "sdk") || strings.Contains(strings.ToLower(dependency), "sqlite")) {
					failures = append(failures, fmt.Errorf("%s: standalone alva-tui cannot transitively import %s", strings.Join(next, " -> "), dependency))
				}
				// Standalone developer/eval CLI must never pull Hub or SQLite.
				if under(root, "cmd/alva-dev") &&
					(under(dependency, "apps/hub") || strings.Contains(strings.ToLower(dependency), "sqlite")) {
					failures = append(failures, fmt.Errorf("%s: standalone alva-dev cannot transitively import %s", strings.Join(next, " -> "), dependency))
				}
				// Standalone Artideck core must stay pure stdlib + platform/system/* only.
				if under(root, "apps/artideck") && !under(dependency, "apps/artideck") && !under(dependency, "platform/system") &&
					(under(dependency, "apps") || under(dependency, "sdk") || under(dependency, "integration") ||
						under(dependency, "platform") || under(dependency, "extension") || under(dependency, "harness") ||
						under(dependency, "cmd") || strings.Contains(dependency, ".")) {
					failures = append(failures, fmt.Errorf("%s: standalone apps/artideck cannot transitively import %s", strings.Join(next, " -> "), dependency))
				}
				// guishare core must never import apps/hub/product (only leaf guishare/hubadapter bridges them).
				if under(root, "apps/hub/workbench/guishare") && !under(root, "apps/hub/workbench/guishare/hubadapter") && under(dependency, "apps/hub/product") {
					failures = append(failures, fmt.Errorf("%s: guishare core cannot transitively import %s", strings.Join(next, " -> "), dependency))
				}
				_, local := graph[dependency]
				if reason := forbidden(root, dependency, imported != dependency || local || workspacePackage(dependency)); reason != "" {
					failures = append(failures, fmt.Errorf("%s: %s", strings.Join(next, " -> "), reason))
				}
				if _, local := graph[dependency]; local && !visited[dependency] {
					visited[dependency] = true
					walk(dependency, next)
				}
			}
		}
		walk(root, []string{root})
	}
	return failures
}

func under(name, prefix string) bool { return name == prefix || strings.HasPrefix(name, prefix+"/") }

// Graph membership also catches a future workspace top-level directory, rather
// than letting an outdated list turn a local package into a standard-library one.
func workspacePackage(name string) bool {
	for _, prefix := range []string{"sdk", "integration", "extension", "harness", "platform", "apps", commandRoot, "tests", "tools", "examples"} {
		if under(name, prefix) {
			return true
		}
	}
	return legacyWorkspacePackage(name)
}

func legacyWorkspacePackage(name string) bool {
	for _, prefix := range []string{"llm", "kernel", "agent", "app", "host", "desktop", "protocol", "engine", "hub", "native", "storage", "sandbox", "apps/cmd", "architecture", "apps/desktop", "extension/builtin", "extension/tooling", "platform/system/httpjson"} {
		if under(name, prefix) {
			return true
		}
	}
	return false
}

func forbidden(root, dependency string, local bool) string {
	if under(root, "platform/system/ghosttyvt") || under(root, "platform/system/localpty") {
		for _, layer := range []string{"sdk", "extension", "harness", "integration", "apps"} {
			if under(dependency, layer) {
				return "terminal primitives must remain independent of application layers"
			}
		}
	}
	if (testSupport(dependency) || dependency == "testing") && !testSupport(root) && !under(root, "tests") && !under(root, "tools") {
		return "runtime packages cannot depend on testing or conformance helpers"
	}
	if under(root, "examples") && local && !under(dependency, "sdk") && dependency != root {
		return "external SDK examples may use only public SDK packages and standard library"
	}
	if under(dependency, "examples") && !under(root, "examples") {
		return "external consumer examples are not runtime dependencies"
	}
	if under(root, "platform/system/privatefs") && local && dependency != root {
		return "private filesystem primitives cannot depend on storage implementations or execution/product policy"
	}
	if under(root, "platform/sandbox/plugin") && dependency != root && !under(dependency, "github.com/tetratelabs/wazero") && (local || strings.Contains(dependency, ".")) {
		return "WASM plugin execution peer may use only stdlib and wazero; protocol, SDK, grants and storage belong to consumers"
	}
	if root == "platform/storage" || root == "platform/storage/redaction" {
		if (local && dependency != root && dependency != "platform/storage/blob" && !under(dependency, "sdk")) || (!local && strings.Contains(dependency, ".")) {
			return "shared storage contracts and redaction cannot select a provider or import execution/product policy"
		}
	}
	if concreteStorage(dependency) && !storageComposition(root) && !storageImplementation(root) {
		return "storage consumers must use shared ports throughout; concrete providers belong only to implementation or explicit outer composition"
	}
	if (dependency == "database/sql" || under(dependency, "github.com/ncruces/go-sqlite3")) && !storageImplementation(root) && !storageComposition(root) {
		return "SQL is private to storage implementations, never a consumer's error or persistence protocol"
	}
	if under(root, "platform/storage/blob") {
		allowedLocal := dependency == "platform/storage/blob" || dependency == root
		if (local && !allowedLocal) || (!local && strings.Contains(dependency, ".")) {
			return "immutable byte storage ports/adapters must remain independent of SQL, SDK, execution and product policy"
		}
	}
	if root == "harness/durable" {
		if (local && dependency != "harness/durable" && dependency != "extension/interaction" && dependency != "platform/system/strictjson" && !under(dependency, "sdk")) || (!local && strings.Contains(dependency, ".")) {
			return "durable wait orchestration must remain portable; native persistence is an outer adapter"
		}
	}
	if under(root, "apps/webreader") && local && (under(dependency, "apps/hub") || under(dependency, "apps/ui")) {
		return "web reading must remain usable without Hub or a desktop window"
	}
	if under(root, "apps/projectfiles") || under(root, "apps/internal/projectpath") {
		if local && !under(dependency, "apps/projectfiles") && !under(dependency, "apps/internal/projectpath") &&
			!under(dependency, "platform/system") {
			return "standalone project browsing must remain SDK-free and independent of platform/host/workspace, Hub, UI, Git runner or storage backend"
		}
	}
	if under(root, "platform/host/workspace") && local && !under(dependency, "sdk") && !under(dependency, "platform/system") && !under(dependency, "platform/host/workspace") {
		return "workspace filesystem cannot depend on extensions, harness, storage or the host execution parent"
	}
	if under(root, "platform/host") && local && under(dependency, "harness") {
		return "native execution host consumes only its Runner port; harness services are resolved by applications"
	}
	if (under(dependency, "tests") || under(dependency, "tools")) && !under(root, "tests") && !under(root, "tools") {
		return "production packages cannot depend on repository validation or maintenance tools"
	}
	if under(root, "apps/ui") && (under(dependency, "apps/direct") || under(dependency, "apps/hub") || under(dependency, "harness") || under(dependency, "platform/host") || under(dependency, "integration/engine")) {
		return "shared presentation cannot acquire product or execution ownership"
	}
	if under(root, "apps/ui") && (under(dependency, "sdk") || under(dependency, "platform/storage")) {
		return "shared presentation receives application-classified views, never SDK records or storage types"
	}
	if under(root, sharedKitRoot) {
		// Alva Kit (ADR 0014) is a skin over MyGo: standard library, MyGo and itself only. chat, modules,
		// the products and everything below them depend on the kit, never the reverse.
		if local && !under(dependency, sharedKitRoot) {
			return "Alva Kit depends only on the standard library, MyGo and itself; chat, modules, products, SDK and harness depend on the kit, not the reverse"
		}
		if !local && strings.Contains(dependency, ".") && !under(dependency, "github.com/egoist/mygo") {
			return "Alva Kit has no third-party dependency besides MyGo"
		}
		for _, pure := range []string{"apps/ui/kit/icon", "apps/ui/kit/internal", "apps/ui/kit/theme/internal"} {
			if under(root, pure) && under(dependency, "github.com/egoist/mygo") {
				return "kit data, generator and state-scope packages stay framework-free so token and icon tests run without MyGo"
			}
		}
	}
	if under(root, "extension/utility/timer") {
		if (local && !under(dependency, "sdk") && !under(dependency, "extension/utility/timer")) || (!local && strings.Contains(dependency, ".")) {
			return "portable timer Tool may depend only on standard library and SDK, never native Plugin/storage/host"
		}
	}
	// These packages implement portable operations. A same-named native child
	// is a consumer, never an implicit dependency of the ordinary Tools.
	switch root {
	case "extension/planning", "extension/interaction", "extension/utility", "platform/system/strictjson":
		if (local && dependency != root && !under(dependency, "sdk") && dependency != "platform/system/strictjson") || (!local && strings.Contains(dependency, ".")) {
			return "portable extension operations may use only SDK, standard library and the pure strictjson helper, never native adapters or storage"
		}
	}
	if under(root, "integration/llm/codec/internal/magpie") {
		allowed := map[string]bool{"bytes": true, "cmp": true, "crypto/sha256": true, "encoding/base64": true, "encoding/hex": true, "encoding/json": true, "errors": true, "fmt": true, "maps": true, "net/netip": true, "net/url": true, "path": true, "regexp": true, "slices": true, "sort": true, "strconv": true, "strings": true, "sync/atomic": true, "time": true, "unicode/utf8": true, "github.com/tidwall/gjson": true}
		if !allowed[dependency] {
			return "absorbed Magpie conversion is limited to pure value/JSON helpers"
		}
	}

	if legacyWorkspacePackage(dependency) {
		return "retired workspace import path cannot become a compatibility layer"
	}
	if under(root, "integration/llm/codec") {
		if dependency == "net/http" || dependency == "net" {
			return "pure codec does not own HTTP or network I/O"
		}
		if local && dependency != "sdk/llm/wire" && !under(dependency, "integration/llm/codec") {
			return "pure protocol codec may consume wire, never execution/HTTP/product policy"
		}
	}
	if under(root, "sdk/llm/wire") || under(root, "sdk/kernel/bus") {
		if local {
			return "L0 must have no workspace dependencies"
		}
	}
	if under(root, "sdk/sandbox/abi") && dependency != "sdk/llm/wire" {
		if local {
			return "sandbox ABI may share wire values, never runtime/host/product policy"
		}
		if strings.Contains(dependency, ".") {
			return "sandbox ABI must be standard-library and pure wire values only"
		}
	}
	if under(root, "sdk/kernel") && under(dependency, "sdk/agent") {
		return "kernel cannot depend on agent semantics or SDK assembly"
	}
	if under(root, "sdk/kernel/abi") && under(dependency, "sdk/kernel/core") {
		return "execution contracts cannot import their implementation"
	}
	if under(root, "sdk") {
		if local && !under(dependency, "sdk") {
			return "portable SDK cannot import a concrete provider, protocol, host or product"
		}
		if !under(root, "sdk/sandbox/abi") && under(dependency, "sdk/sandbox/abi") {
			return "agent/kernel SDK cannot acquire sandbox-specific policy through the SDK container"
		}
		if !local && strings.Contains(dependency, ".") {
			return "portable SDK must remain standard-library only"
		}
	}
	if under(dependency, "github.com/egoist/mygo") && !desktopPackage(root) && !under(root, commandRoot) {
		return "desktop framework is confined to desktop products and command entries, not all apps"
	}
	if root == "integration/engine" {
		if local || strings.Contains(dependency, ".") {
			return "engine contract root must remain standard-library only"
		}
	}
	if root == "apps/hub" || under(root, "apps/hub/core") {
		if (local && dependency != "integration/engine") || (!local && strings.Contains(dependency, ".")) {
			return "Hub dispatcher depends only on the engine contract root and standard library, never its own product/bootstrap subpackages"
		}
	}
	if root == "cmd/alva" || root == "cmd/alva-desktop" || under(root, "apps/direct/desktop") || under(root, "apps/direct") {
		if under(dependency, "integration/engine") || under(dependency, "apps/hub") {
			return "native harness entry cannot depend on multi-engine Hub runtime"
		}
	}
	if under(dependency, commandRoot) && !under(root, commandRoot) {
		return "libraries and products cannot depend on executable entrypoints"
	}
	if !under(root, "apps") && !under(root, commandRoot) && under(dependency, "apps") {
		return "SDK, harness, integrations and platform cannot depend upward on applications"
	}
	return ""
}

func testSupport(name string) bool {
	return under(name, "sdk/kernel/abi/sessiontest") || under(name, "platform/storage/storagetest") || under(name, "platform/storage/blob/blobtest") || under(name, "apps/ui/kit/kittest")
}

func concreteStorage(name string) bool {
	for _, prefix := range []string{"platform/storage/session", "platform/storage/memory", "platform/storage/bindings", "platform/storage/blob/directory", "platform/storage/blob/memory", "apps/hub/sqlite"} {
		if under(name, prefix) {
			return true
		}
	}
	return false
}
func storageComposition(name string) bool {
	return under(name, commandRoot) || name == "apps/hub/bootstrap"
}
func storageImplementation(name string) bool {
	return concreteStorage(name) || name == "platform/storage/sqlite"
}

func TestRelayAndTerminalBoundaries(t *testing.T) {
	for root, deps := range map[string][]string{
		"cmd/alva-relay":            {"apps/hub", "apps/projectfiles", "sdk/kernel/abi", "harness/coding", "platform/system/ghosttyvt", "platform/system/localpty", "integration/protocol/herdr", "apps/hub/sqlite", "platform/storage/sqlite", "modernc.org/sqlite"},
		"apps/relay/server":         {"apps/hub", "apps/projectfiles", "sdk/kernel/abi", "harness/coding", "platform/system/ghosttyvt", "platform/system/localpty", "integration/protocol/herdr", "apps/hub/sqlite", "platform/storage/sqlite", "modernc.org/sqlite"},
		"cmd/alva-plugin-exec":      {"apps/hub/bootstrap", "harness/coding", "apps/hub/workbench"},
		"cmd/alva-tui":              {"apps/hub/bootstrap", "harness/coding", "sdk/kernel/abi", "apps/hub/sqlite", "platform/storage/sqlite"},
		"cmd/alva-dev":              {"apps/hub", "apps/hub/sqlite", "platform/storage/sqlite"},
		"apps/artideck":             {"apps/hub", "sdk/kernel/abi", "platform/storage/sqlite"},
		"apps/hub/workbench/guishare": {"apps/hub/product"},
		"platform/system/ghosttyvt": {"apps/hub", "sdk/kernel/abi", "extension/tools"},
		"platform/system/localpty":  {"integration/engine", "harness/coding"},
	} {
		for _, dep := range deps {
			if len(validate(importGraph{root: {dep}})) == 0 {
				t.Errorf("allowed %s -> %s", root, dep)
			}
		}
	}
	// Verify transitive rejection through an intermediate local package.
	if len(validate(importGraph{"cmd/alva-relay": {"apps/relay/server"}, "apps/relay/server": {"platform/system/ghosttyvt"}, "platform/system/ghosttyvt": nil})) == 0 {
		t.Error("allowed transitive cmd/alva-relay -> apps/relay/server -> ghosttyvt")
	}
}

func TestFirewallRejectsTransitiveHostDependency(t *testing.T) {
	errors := validate(importGraph{"sdk/agent/core": {"sdk/kernel/abi"}, "sdk/kernel/abi": {"platform/host"}, "platform/host": nil})
	if len(errors) == 0 {
		t.Fatal("SDK -> contracts -> host must fail")
	}
	var chain bool
	for _, err := range errors {
		chain = chain || strings.Contains(err.Error(), "sdk/agent/core -> sdk/kernel/abi -> platform/host")
	}
	if !chain {
		t.Fatal("diagnostic must show the transitive dependency path")
	}
}

func TestFirewallRejectsTransitiveUnknownWorkspaceDependency(t *testing.T) {
	graph := importGraph{
		"sdk/agent/core": {"sdk/kernel/abi"},
		"sdk/kernel/abi": {"future/runtime"},
		"future/runtime": {"context"},
	}
	for _, failure := range validate(graph) {
		if strings.Contains(failure.Error(), "sdk/agent/core -> sdk/kernel/abi -> future/runtime") {
			return
		}
	}
	t.Fatal("unknown new workspace containers must fail through the entire transitive SDK path")
}

func TestFirewallRetainsExplicitModuleImportIdentity(t *testing.T) {
	// No scanned source node is required: a generated, excluded or missing local
	// package must not turn into an apparent standard-library dependency.
	graph := importGraph{
		"sdk/agent/core": {module + "sdk/kernel/abi"},
		"sdk/kernel/abi": {module + "future/runtime"},
	}
	for _, failure := range validate(graph) {
		if strings.Contains(failure.Error(), "sdk/agent/core -> sdk/kernel/abi -> future/runtime") {
			return
		}
	}
	t.Fatal("explicit module imports must retain local identity even without a source node")
}

func TestFirewallRejectsKernelAgentAndFrameworkLeakage(t *testing.T) {
	for _, graph := range []importGraph{
		{"sdk/kernel/core": {"sdk/agent/abi"}},
		{"sdk/kernel/abi": {"sdk/kernel/core"}},
		{"sdk/kernel/bus": {"sdk/llm/wire"}},
		{"harness": {"github.com/egoist/mygo/ui"}},
		{"sdk/agent/core": {"net/http", "github.com/egoist/mygo"}},
		{"apps/hub/core": {"harness"}},
		{"apps/hub": {"platform/storage/session"}},
		{"sdk/agent/context": {"platform/storage/session"}},
		{"sdk/agent/memory": {"platform/system/process"}},
		{"sdk/llm/wire": {"sdk/sandbox/abi"}},
		{"sdk/agent/core": {"sdk/sandbox/abi"}},
		{"sdk/sandbox/abi": {"platform/sandbox/host"}},
		{"sdk/sandbox/abi": {"sdk/kernel/abi"}},
		{"sdk/sandbox/abi": {"github.com/tetratelabs/wazero"}},
		{"sdk/kernel/abi": {"github.com/example/js-engine"}},
		{"cmd/alva": {"integration/engine"}},
		{"cmd/alva-desktop": {"apps/hub"}},
		{"sdk/kernel/abi": {"integration/llm/codec"}, "integration/llm/codec": {"github.com/QuantumNous/new-api/relaykit/dto"}},
		{"harness": {"github.com/QuantumNous/new-api/relaykit/dto"}},
		{"integration/llm/provider": {"github.com/QuantumNous/new-api/relaykit/dto"}},
		{"integration/llm/codec": {"sdk/kernel/abi"}},
		{"integration/llm/codec": {"github.com/QuantumNous/new-api/relaykit/relayconvert"}},
		{"integration/llm/provider": {"integration/llm/codec/internal/magpie"}},
		{"integration/llm/codec/internal/magpie": {"os"}},
		{"integration/llm/codec/internal/magpie": {"integration/llm/provider"}},
		{"integration/llm/codec/internal/magpie": {"github.com/yetone/magpie/internal/provider"}},
		{"integration/llm/codec": {"net/http", "integration/llm/provider"}},
	} {
		if failures := validate(graph); len(failures) == 0 {
			t.Errorf("forbidden graph accepted: %v", graph)
		}
	}
}

func TestFirewallAcceptsSeparateSDKHarnessAndNativeUI(t *testing.T) {
	graph := importGraph{
		"sdk/llm/wire": {"encoding/json"}, "sdk/kernel/bus": {"sync"},
		"sdk/kernel/abi": {"sdk/llm/wire", "context"}, "sdk/kernel/core": {"sdk/kernel/abi", "sdk/llm/wire"},
		"sdk/agent/core": {"sdk/kernel/core", "sdk/kernel/abi"}, "harness": {"sdk/agent/core"},
		"sdk/sandbox/abi": {"sdk/llm/wire", "encoding/json"},
		"platform/host":   {"sdk/kernel/abi", "sdk/kernel/bus", "sdk/llm/wire"}, "apps/direct/desktop": {"platform/host", "github.com/egoist/mygo/ui"},
		"cmd/alva": {"platform/host"}, "cmd/alva-desktop": {"apps/direct/desktop"},
		"apps/gateway": {"integration/llm/codec"}, "integration/llm/provider": {"integration/llm/codec"},
		"integration/llm/codec":                 {"sdk/llm/wire", "integration/llm/codec/internal/magpie"},
		"integration/llm/codec/internal/magpie": {"encoding/json", "github.com/tidwall/gjson"},
		"integration/engine":                    {"context"}, "apps/hub": {"integration/engine", "sync"},
		"apps/hub/product":        {"apps/hub", "integration/engine/alva"},
		"integration/engine/alva": {"harness"},
		"apps/hub/desktop":        {"apps/hub/product", "github.com/egoist/mygo/ui"},
		"cmd/alva-hub-desktop":    {"apps/hub/desktop"},
		"cmd/alva-hub":            {"apps/hub/bootstrap", "apps/hub/product"},
	}
	if failures := validate(graph); len(failures) != 0 {
		t.Fatal(failures)
	}
}

func TestFirewallRejectsContainerAndTransitiveBypasses(t *testing.T) {
	for name, graph := range map[string]importGraph{
		"Hub bootstrap is not its contract":      {"apps/hub": {"apps/hub/bootstrap"}},
		"Hub product is not its contract":        {"apps/hub": {"apps/hub/product"}},
		"Hub SQLite is not its contract":         {"apps/hub": {"apps/hub/sqlite"}},
		"Hub server is not its contract":         {"apps/hub": {"apps/hub/server"}},
		"Hub desktop is not its contract":        {"apps/hub": {"apps/hub/desktop"}},
		"Hub adapter is not engine ABI":          {"apps/hub": {"integration/engine/alva"}},
		"Hub third party dependency":             {"apps/hub": {"example.com/runtime"}},
		"engine ABI imports its adapter":         {"integration/engine": {"integration/engine/process"}},
		"engine ABI imports SDK":                 {"integration/engine": {"sdk/llm/wire"}},
		"engine ABI third party dependency":      {"integration/engine": {"example.com/runtime"}},
		"gateway is not desktop":                 {"apps/gateway": {"github.com/egoist/mygo/ui"}},
		"Hub product is not desktop":             {"apps/hub/product": {"github.com/egoist/mygo/ui"}},
		"Hub bootstrap is not desktop":           {"apps/hub/bootstrap": {"github.com/egoist/mygo/ui"}},
		"apps prefix is not desktop":             {"apps/other": {"github.com/egoist/mygo/ui"}},
		"desktop prefix is exact":                {"apps/direct/desktop-extra": {"github.com/egoist/mygo/ui"}},
		"project browser cannot own Hub":         {"apps/projectfiles": {"apps/hub/product"}},
		"web reader cannot own a Hub session":    {"apps/webreader": {"apps/hub"}},
		"web reader cannot inherit desktop UI":   {"apps/webreader": {"apps/internal/reader"}, "apps/internal/reader": {"apps/ui/kit"}},
		"project browser cannot inherit UI":      {"apps/projectfiles": {"apps/internal/projectpath"}, "apps/internal/projectpath": {"apps/ui/kit"}},
		"shared UI cannot own direct":            {"apps/ui/chat": {"apps/direct"}},
		"workspace cannot own file tools":        {"platform/host/workspace": {"extension/files"}},
		"workspace cannot own harness":           {"platform/host/workspace": {"harness"}},
		"workspace cannot own controller":        {"platform/host/workspace": {"platform/host"}},
		"host cannot own harness":                {"platform/host": {"harness"}},
		"host cannot own harness via workspace":  {"platform/host/workspace": {"harness"}},
		"shared UI cannot own SDK records":       {"apps/ui/chat": {"sdk/kernel/abi"}},
		"shared UI cannot own storage":           {"apps/ui/chat": {"platform/storage"}},
		"WASM peer cannot own protocol":          {"platform/sandbox/plugin": {"integration/protocol/aep"}},
		"WASM peer cannot own SDK":               {"platform/sandbox/plugin": {"sdk/kernel/abi"}},
		"WASM peer cannot own storage":           {"platform/sandbox/plugin": {"platform/storage"}},
		"WASM peer cannot inherit product":       {"platform/sandbox/plugin": {"github.com/tetratelabs/wazero"}, "github.com/tetratelabs/wazero": {"apps/hub"}},
		"shared UI cannot own Hub":               {"apps/ui/chat": {"apps/hub/product"}},
		"shared UI cannot own execution":         {"apps/ui/modules": {"platform/host"}},
		"shared UI cannot inherit execution":     {"apps/ui/chat": {"platform/storage/session"}, "platform/storage/session": {"harness"}},
		"shared UI cannot own engines":           {"apps/ui/chat": {"integration/engine"}},
		"UI container is not an allowlist":       {"apps/ui/other": {"github.com/egoist/mygo/ui"}},
		"chat prefix is exact":                   {"apps/ui/chat-extra": {"github.com/egoist/mygo/ui"}},
		"kit cannot own Hub":                     {"apps/ui/kit": {"apps/hub/product"}},
		"kit cannot depend on chat":              {"apps/ui/kit": {"apps/ui/chat"}},
		"kit cannot depend on modules":           {"apps/ui/kit/gallery": {"apps/ui/modules"}},
		"kit cannot depend on the SDK":           {"apps/ui/kit": {"sdk/llm/wire"}},
		"kit cannot depend on direct":            {"apps/ui/kit": {"apps/direct/desktop"}},
		"kit has no third party":                 {"apps/ui/kit": {"example.com/runtime"}},
		"kit inherits no product":                {"apps/ui/kit": {"platform/system/process"}},
		"kit icon data is pure":                  {"apps/ui/kit/icon": {"github.com/egoist/mygo/ui"}},
		"kit scopes are framework-free":          {"apps/ui/kit/internal/force": {"github.com/egoist/mygo/ui"}},
		"kit generator is pure":                  {"apps/ui/kit/theme/internal/gen": {"github.com/egoist/mygo/ui"}},
		"blocks cannot own Hub":                  {"apps/ui/kit/blocks": {"apps/hub/product"}},
		"blocks cannot own engines":              {"apps/ui/kit/blocks": {"integration/engine"}},
		"blocks cannot own direct":               {"apps/ui/kit/blocks": {"apps/direct/desktop"}},
		"blocks cannot use the SDK":              {"apps/ui/kit/blocks": {"sdk/agent/abi"}},
		"kit cannot import blocks upward third":  {"apps/ui/kit/blocks": {"example.com/runtime"}},
		"kit prefix is exact":                    {"apps/ui/kit-extra": {"github.com/egoist/mygo/ui"}},
		"kittest cannot own products":            {"apps/ui/kit/kittest": {"apps/hub/product"}},
		"command prefix is exact":                {"cmd-extra": {"github.com/egoist/mygo/ui"}},
		"SDK cannot import an unscanned entry":   {"sdk/agent/core": {"cmd/future"}},
		"platform cannot import an entry":        {"platform/system/process": {"cmd/alva"}},
		"products cannot import an entry":        {"apps/hub/product": {"cmd/alva-hub"}},
		"retired command location":               {"cmd/alva": {"apps/cmd/alva"}},
		"production cannot import validation":    {"harness": {"tests/architecture"}},
		"production cannot import probes":        {"apps/direct": {"tests/extensibility"}},
		"production cannot import tools":         {"cmd/alva": {"tools/qa"}},
		"transitive CLI engine import":           {"cmd/alva": {"platform/host"}, "platform/host": {"integration/engine"}},
		"transitive desktop Hub import":          {"apps/direct/desktop": {"platform/host"}, "platform/host": {"apps/hub"}},
		"transitive desktop entry adapter":       {"cmd/alva-desktop": {"apps/direct/desktop"}, "apps/direct/desktop": {"integration/engine/alva"}},
		"persistent direct is not a Hub bridge":  {"apps/direct": {"platform/host"}, "platform/host": {"apps/hub/product"}},
		"transitive harness apps import":         {"harness": {"platform/host"}, "platform/host": {"apps/direct/desktop"}},
		"system upwards apps import":             {"platform/system/process": {"cmd/alva"}},
		"storage upwards apps import":            {"platform/storage/session": {"apps/hub"}},
		"blob port cannot load SQLite":           {"platform/storage/blob": {"platform/storage/sqlite"}},
		"blob port cannot load its adapter":      {"platform/storage/blob": {"platform/storage/blob/directory"}},
		"volatile blobs cannot load SDK":         {"platform/storage/blob/memory": {"sdk/kernel/abi"}},
		"blob adapter cannot inherit SQL":        {"platform/storage/blob/directory": {"platform/storage/blob"}, "platform/storage/blob": {"github.com/ncruces/go-sqlite3"}},
		"engine adapter upwards apps":            {"integration/engine/alva": {"apps/hub/product"}},
		"protocol upwards apps":                  {"integration/protocol/mcp": {"apps/hub/bootstrap"}},
		"extension upwards apps":                 {"extension/mcp": {"apps/hub/product"}},
		"timer is not its native Plugin":         {"extension/utility/timer": {"extension/utility"}},
		"timer cannot load native storage":       {"extension/utility/timer": {"platform/storage/session"}},
		"timer cannot load external SQLite":      {"extension/utility/timer": {"github.com/ncruces/go-sqlite3"}},
		"planning cannot load native adapter":    {"extension/planning": {"extension/planning/native"}},
		"durable cannot load its native adapter": {"harness/durable": {"harness/durable/journal"}},
		"durable cannot inherit native storage":  {"harness/durable": {"extension/interaction"}, "extension/interaction": {"platform/storage/session"}},
		"durable cannot load a provider":         {"harness/durable": {"integration/llm/provider"}},
		"question cannot load native storage":    {"extension/interaction": {"platform/storage/session"}},
		"utility cannot load host execution":     {"extension/utility": {"platform/host"}},
		"portable helper cannot hide SQLite":     {"extension/utility": {"platform/system/strictjson"}, "platform/system/strictjson": {"github.com/ncruces/go-sqlite3"}},
		"portable question cannot load browser":  {"extension/interaction": {"extension/browser"}},
		"portable planning stays provider-free":  {"extension/planning": {"integration/llm/provider"}},
		"SDK new local top directory":            {"sdk/agent/core": {"future/runtime"}, "future/runtime": nil},
		"codec new local top directory":          {"integration/llm/codec": {"future/runtime"}, "future/runtime": nil},
		"SDK third party via another SDK":        {"sdk/agent/core": {"sdk/kernel/abi"}, "sdk/kernel/abi": {"example.com/runtime"}},
	} {
		t.Run(name, func(t *testing.T) {
			if failures := validate(graph); len(failures) == 0 {
				t.Fatalf("forbidden graph accepted: %v", graph)
			}
		})
	}
}

func TestL0RejectsEveryWorkspaceContainerAndUnknownPackage(t *testing.T) {
	for _, root := range []string{"sdk/llm/wire", "sdk/kernel/bus", "sdk/sandbox/abi"} {
		for _, dependency := range []string{"sdk/agent/abi", "integration/llm/codec", "extension/builtin", "harness", "platform/system/process", "apps/hub", "architecture", "future/runtime"} {
			t.Run(root+"->"+dependency, func(t *testing.T) {
				if failures := validate(importGraph{root: {dependency}, dependency: nil}); len(failures) == 0 {
					t.Fatal("L0 acquired workspace dependency through a container")
				}
			})
		}
	}
}

func TestFirewallRejectsRetiredImportPaths(t *testing.T) {
	for _, retired := range []string{"llm/wire", "kernel/abi", "agent/core", "app", "host", "desktop", "protocol/mcp", "engine", "hub", "cmd/alva", "native/process", "storage/session", "sandbox/abi"} {
		t.Run(retired, func(t *testing.T) {
			if failures := validate(importGraph{"harness": {retired}}); len(failures) == 0 {
				t.Fatalf("retired import %s could silently bypass the moved source graph", retired)
			}
		})
	}
}

func allowedStorageImport(file, imported string) bool {
	if strings.HasPrefix(file, "apps/hub/bootstrap/") && concreteStorage(imported) {
		return file == "apps/hub/bootstrap/storage.go"
	}
	if filepath.ToSlash(filepath.Dir(file)) == "platform/storage" && (imported == "os" || imported == "net/http" || imported == "database/sql") {
		return false
	}
	return true
}

func TestStorageSelectionIsConfinedToExplicitRecipe(t *testing.T) {
	root := goRoot()
	err := filepath.WalkDir(root, func(p string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if skipSourceDirectory(root, p) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		file, err := parser.ParseFile(token.NewFileSet(), p, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		for _, declaration := range file.Imports {
			imported, err := strconv.Unquote(declaration.Path.Value)
			if err != nil {
				return err
			}
			if !allowedStorageImport(filepath.ToSlash(rel), strings.TrimPrefix(imported, module)) {
				t.Errorf("%s selects storage outside the explicit composition recipe: %s", rel, imported)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestStorageFirewallRejectsBackendLeaks(t *testing.T) {
	for name, graph := range map[string]importGraph{
		"Plugin concrete session":               {"extension/media": {"platform/storage/session"}},
		"harness helper hides backend":          {"harness": {"platform/storage/helper"}, "platform/storage/helper": {"platform/storage/session"}},
		"contract imports its implementation":   {"platform/storage": {"platform/storage/session"}},
		"contract inherits SQL":                 {"platform/storage": {"sdk/kernel/abi"}, "sdk/kernel/abi": {"database/sql"}},
		"Inspector depends on provider":         {"integration/engine/alva": {"platform/storage/session"}},
		"UI depends on SQL":                     {"apps/hub/desktop": {"apps/hub/sqlite"}},
		"product classifies SQL errors":         {"apps/hub/product": {"database/sql"}},
		"external runtime selects bindings":     {"integration/engine/process": {"platform/storage/bindings"}},
		"memory service selects backend":        {"extension/memory": {"platform/storage/memory"}},
		"directory primitive inherits database": {"platform/system/privatefs": {"platform/storage/sqlite"}},
		"runtime imports conformance helper":    {"extension/media": {"platform/storage/storagetest"}},
		"runtime hides test helper dependency":  {"sdk/kernel/abi": {"sdk/kernel/abi/helper"}, "sdk/kernel/abi/helper": {"sdk/kernel/abi/sessiontest"}},
		"external example pulls platform":       {"examples/sdk-agent": {"platform/storage"}},
		"conformance helper chooses database":   {"platform/storage/storagetest": {"platform/storage/session"}},
	} {
		t.Run(name, func(t *testing.T) {
			if failures := validate(graph); len(failures) == 0 {
				t.Fatal("concrete backend leaked through storage port", graph)
			}
		})
	}
	if allowedStorageImport("apps/hub/bootstrap/assembly.go", "platform/storage/session") {
		t.Fatal("runtime recipe can select an implicit provider")
	}
	if !allowedStorageImport("apps/hub/bootstrap/storage.go", "platform/storage/session") {
		t.Fatal("explicit stock recipe was rejected")
	}
}

func TestStorageFirewallAcceptsSharedPortsAndExplicitComposition(t *testing.T) {
	graph := importGraph{
		"platform/storage":         {"context", "sdk/kernel/abi", "sdk/agent/memory", "platform/storage/blob"},
		"platform/storage/blob":    {"context"},
		"extension/media":          {"platform/storage"},
		"harness":                  {"platform/storage"},
		"apps/hub/product":         {"platform/storage", "apps/hub"},
		"apps/hub/bootstrap":       {"apps/hub/product", "platform/storage/session", "apps/hub/sqlite"},
		"platform/storage/session": {"platform/storage", "platform/storage/sqlite"},
		"apps/hub/sqlite":          {"apps/hub", "platform/storage/sqlite"},
		"platform/storage/sqlite":  {"database/sql", "github.com/ncruces/go-sqlite3/driver"},
		"cmd/alva":                 {"platform/storage/session", "harness"},
	}
	if failures := validate(graph); len(failures) != 0 {
		t.Fatal(failures)
	}
}

var (
	productInterfaceRoots  = []string{"apps/hub/desktop", "apps/hub/server", "cmd/alva-hub", "cmd/alva-plugin-exec", "cmd/alva-tui", "apps/hub/desktopapi", "apps/hub/workbench", "cmd/alva-hub-desktop", "cmd/alva-hub-server", "cmd/alva-relay"}
	productInterfaceFields = map[string]bool{"Store": true, "Runtime": true, "Repository": true}
)

func TestHubEntriesUseProductServicesOnly(t *testing.T) {
	root := goRoot()
	var violations []string
	for _, base := range productInterfaceRoots {
		err := filepath.WalkDir(filepath.Join(root, base), func(file string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() {
				if entry.Name() == "testdata" || entry.Name() == "assets" {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(file, ".go") || strings.HasSuffix(file, "_test.go") {
				return nil
			}
			set := token.NewFileSet()
			parsed, err := parser.ParseFile(set, file, nil, parser.SkipObjectResolution)
			if err != nil {
				return err
			}
			packages := map[string]bool{}
			for _, spec := range parsed.Imports {
				importPath, err := strconv.Unquote(spec.Path.Value)
				if err != nil {
					continue
				}
				name := path.Base(importPath)
				if len(name) > 1 && name[0] == 'v' && strings.Trim(name[1:], "0123456789") == "" {
					name = path.Base(path.Dir(importPath))
				}
				name = strings.TrimSuffix(strings.TrimPrefix(name, "go-"), ".go")
				if spec.Name != nil {
					name = spec.Name.Name
				}
				packages[name] = true
			}
			ast.PreorderStack(parsed, nil, func(node ast.Node, stack []ast.Node) bool {
				selector, ok := node.(*ast.SelectorExpr)
				if !ok || !productInterfaceFields[selector.Sel.Name] {
					return true
				}
				if ident, ok := selector.X.(*ast.Ident); ok && packages[ident.Name] {
					return true
				}
				if call, ok := stack[len(stack)-1].(*ast.CallExpr); ok && call.Fun == selector && selector.Sel.Name == "Store" {
					// Only these two synchronization calls use Store in product entries.
					switch recv := selector.X.(type) {
					case *ast.Ident:
						if file == filepath.Join(root, "apps/hub/desktopapi/host.go") && recv.Name == "clientLeases" && len(call.Args) == 2 {
							return true
						}
					case *ast.SelectorExpr:
						if file == filepath.Join(root, "apps/hub/workbench/guishare/manager.go") && recv.Sel.Name == "snapshot" && len(call.Args) == 1 {
							return true
						}
					}
				}
				violations = append(violations, fmt.Sprintf("%s (.%s)", set.Position(selector.Pos()), selector.Sel.Name))
				return true
			})
			return nil
		})
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
	}
	sort.Strings(violations)
	for _, violation := range violations {
		t.Errorf("direct product store/runtime/repository use %s: call a product service instead", violation)
	}
}
