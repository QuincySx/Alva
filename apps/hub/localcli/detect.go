package localcli

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/QuincySx/Alva/apps/hub"
)

// Environment is everything detection consults. Tests replace each field;
// CurrentEnvironment reads the running process.
type Environment struct {
	Home        string
	ProcessPath string
	// Shell is the user's login shell. Only its PATH variable is read.
	Shell string
	// LoginPath replaces running Shell (tests). Nil runs LoginShellPath.
	LoginPath func(context.Context) (string, error)
	// KnownDirectories replaces the well-known install directories (tests).
	KnownDirectories func(home string) []string
	// Timeout bounds one `--version` run; zero means 10 seconds.
	Timeout time.Duration
	// GitShims are extra paths DetectGit treats like the macOS /usr/bin/git
	// shim and never runs (tests).
	GitShims []string
	// DeveloperDirectory replaces `xcode-select -p` for DetectGit (tests); nil
	// asks it on macOS only.
	DeveloperDirectory func(context.Context) (string, error)
}

// CurrentEnvironment describes this process. A macOS app started from Finder
// has a short PATH, so the login shell and well-known directories fill it in.
func CurrentEnvironment() Environment {
	home, _ := os.UserHomeDir()
	shell := os.Getenv("SHELL")
	if shell == "" && runtime.GOOS == "darwin" {
		shell = "/bin/zsh"
	}
	return Environment{Home: home, ProcessPath: os.Getenv("PATH"), Shell: shell}
}

// defaultKnownDirectories are common install locations of npm/mise/asdf/nvm
// /Homebrew CLIs and the node they need, after the user's own login PATH.
func defaultKnownDirectories(home string) []string {
	dirs := []string{filepath.Join(home, ".local", "bin"), filepath.Join(home, ".agy", "bin")}
	if runtime.GOOS == "windows" {
		if localAppData := os.Getenv("LOCALAPPDATA"); localAppData != "" {
			dirs = append(dirs, filepath.Join(localAppData, "agy", "bin"))
		}
	}
	for _, pattern := range []string{
		filepath.Join(home, ".local", "share", "mise", "installs", "*", "latest", "node_modules", ".bin"),
		filepath.Join(home, ".local", "share", "mise", "installs", "*", "latest", "bin"),
		filepath.Join(home, ".nvm", "versions", "node", "*", "bin"),
	} {
		matches, _ := filepath.Glob(pattern)
		slices.Sort(matches)
		dirs = append(dirs, matches...)
	}
	return append(dirs,
		filepath.Join(home, ".local", "share", "mise", "shims"),
		filepath.Join(home, ".asdf", "shims"),
		filepath.Join(home, ".volta", "bin"),
		filepath.Join(home, ".bun", "bin"),
		filepath.Join(home, ".npm-global", "bin"),
		filepath.Join(home, "Library", "pnpm"),
		"/opt/homebrew/bin", "/usr/local/bin", "/usr/bin", "/bin", "/usr/sbin", "/sbin")
}

const pathBegin, pathEnd = "__ALVA_LOGIN_PATH_BEGIN__", "__ALVA_LOGIN_PATH_END__"

// LoginShellPath prints only $PATH from the user's login shell: interactive
// first (version managers such as mise usually activate in .zshrc), then a
// plain login shell. Output outside the markers is ignored and discarded.
func LoginShellPath(ctx context.Context, shell, home string) (string, error) {
	switch filepath.Base(shell) {
	case "zsh", "bash", "sh", "ksh", "dash":
	default:
		return "", errors.New("unsupported login shell")
	}
	if !filepath.IsAbs(shell) {
		return "", errors.New("login shell must be absolute")
	}
	script := "printf '\\n%s%s%s\\n' '" + pathBegin + "' \"$PATH\" '" + pathEnd + "'"
	for _, args := range [][]string{{"-i", "-l", "-c", script}, {"-l", "-c", script}} {
		output := runBounded(ctx, 5*time.Second, shell, args, append(withoutKey(os.Environ(), "TERM"), "TERM=dumb"), home, 256<<10)
		text := string(output)
		if start := strings.LastIndex(text, pathBegin); start >= 0 {
			rest := text[start+len(pathBegin):]
			if end := strings.Index(rest, pathEnd); end > 0 {
				return rest[:end], nil
			}
		}
	}
	return "", errors.New("login shell PATH unavailable")
}

// Detect locates each supported CLI and runs `<cli> --version` under the PATH
// it would be started with. One candidate per vendor, in vendor order.
func Detect(ctx context.Context, env Environment) []hub.LocalEngineCandidate {
	return DetectSpecs(ctx, env, hub.BuiltinEngineSpecs())
}

func DetectSpecs(ctx context.Context, env Environment, specs []hub.EngineSpec) []hub.LocalEngineCandidate {
	return DetectSpecsStream(ctx, env, specs, nil)
}

// DetectSpecsStream probes each CLI concurrently and invokes onResult for each
// tool as soon as its own lookup or `--version` finishes, without waiting for
// slower tools.
func DetectSpecsStream(ctx context.Context, env Environment, specs []hub.EngineSpec, onResult func(hub.LocalEngineCandidate)) []hub.LocalEngineCandidate {
	dirs := searchDirectories(ctx, env)
	out := make([]hub.LocalEngineCandidate, len(specs))
	var callbackMu sync.Mutex
	report := func(c hub.LocalEngineCandidate) {
		if onResult == nil {
			return
		}
		callbackMu.Lock()
		defer callbackMu.Unlock()
		onResult(c)
	}
	var wg sync.WaitGroup
	for i, v := range specs {
		if v.Validate() != nil || v.Binary == "" {
			continue
		}
		command := lookPath(dirs, v.Binary)
		if command == "" {
			missing := hub.LocalEngineCandidate{Vendor: v.ID, Name: v.Name, Problem: "未找到"}
			out[i] = missing
			report(missing)
			continue
		}
		wg.Add(1)
		go func(idx int, spec hub.EngineSpec, cmd string) {
			defer wg.Done()
			candidate := probe(ctx, env, dirs, spec, cmd)
			out[idx] = candidate
			report(candidate)
		}(i, v, command)
	}
	wg.Wait()
	return out
}

// Probe checks one executable the user chose by hand.
func Probe(ctx context.Context, env Environment, vendorID, command string) hub.LocalEngineCandidate {
	return ProbeSpecs(ctx, env, hub.BuiltinEngineSpecs(), vendorID, command)
}

func ProbeSpecs(ctx context.Context, env Environment, specs []hub.EngineSpec, vendorID, command string) hub.LocalEngineCandidate {
	for _, v := range specs {
		if v.ID == vendorID && v.Binary != "" && v.Validate() == nil {
			command = filepath.Clean(command)
			if !filepath.IsAbs(command) || !executable(command) {
				return hub.LocalEngineCandidate{Vendor: v.ID, Name: v.Name, Command: command, Problem: "不是可执行文件的绝对路径"}
			}
			return probe(ctx, env, searchDirectories(ctx, env), v, command)
		}
	}
	return hub.LocalEngineCandidate{Vendor: vendorID, Name: vendorID, Problem: "不支持的 CLI"}
}

func probe(ctx context.Context, env Environment, dirs []string, v hub.EngineSpec, command string) hub.LocalEngineCandidate {
	result := hub.LocalEngineCandidate{Vendor: v.ID, Name: v.Name, Command: command}
	// The CLI's own directory comes first (its bundled node, if any), then the
	// same search directories, so a node script finds node like in a terminal.
	path := strings.Join(unique(append([]string{filepath.Dir(command)}, dirs...)), string(os.PathListSeparator))
	if !hub.ValidLocalPath(path) {
		result.Problem = "无法确定运行所需的 PATH"
		return result
	}
	timeout := env.Timeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	environ := append(withoutKey(os.Environ(), "PATH"), "PATH="+path)
	output := runBounded(ctx, timeout, command, []string{"--version"}, environ, env.Home, 4<<10)
	version := firstLine(output)
	if version == "" {
		result.Problem = "无法运行 --version"
		return result
	}
	if v.ValidateVersion != nil {
		if err := v.ValidateVersion(version); err != nil {
			result.Problem = err.Error()
			return result
		}
	}
	result.Version, result.Path = version, path
	if info, err := os.Stat(filepath.Join(env.Home, v.ProfileDirectory)); v.ProfileDirectory != "" && err == nil && info.IsDir() && filepath.IsAbs(env.Home) {
		result.ConfigDirectory = filepath.Join(env.Home, v.ProfileDirectory)
	}
	return result
}

// runBounded returns combined output only when the process exits successfully.
func runBounded(ctx context.Context, timeout time.Duration, name string, args, environ []string, dir string, limit int) []byte {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = environ
	if filepath.IsAbs(dir) {
		cmd.Dir = dir
	}
	output := &boundedBuffer{limit: limit}
	cmd.Stdout, cmd.Stderr = output, output
	// A grandchild holding the pipe open cannot keep detection waiting.
	cmd.WaitDelay = time.Second
	if err := cmd.Run(); err != nil {
		// A login shell may exit non-zero after printing PATH; callers parse markers.
		if strings.Contains(output.String(), pathEnd) {
			return output.Bytes()
		}
		return nil
	}
	return output.Bytes()
}

type boundedBuffer struct {
	bytes.Buffer
	limit int
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	if room := b.limit - b.Len(); room > 0 {
		if len(p) > room {
			b.Buffer.Write(p[:room])
		} else {
			b.Buffer.Write(p)
		}
	}
	return len(p), nil
}

func firstLine(output []byte) string {
	for _, line := range strings.Split(string(output), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || !utf8.ValidString(line) || strings.ContainsRune(line, '\x00') {
			continue
		}
		if utf8.RuneCountInString(line) > 120 {
			line = string([]rune(line)[:120])
		}
		return line
	}
	return ""
}

func searchDirectories(ctx context.Context, env Environment) []string {
	var dirs []string
	login := env.LoginPath
	if login == nil {
		login = func(ctx context.Context) (string, error) { return LoginShellPath(ctx, env.Shell, env.Home) }
	}
	if path, err := login(ctx); err == nil {
		dirs = append(dirs, filepath.SplitList(path)...)
	}
	dirs = append(dirs, filepath.SplitList(env.ProcessPath)...)
	known := env.KnownDirectories
	if known == nil {
		known = defaultKnownDirectories
	}
	if filepath.IsAbs(env.Home) {
		dirs = append(dirs, known(env.Home)...)
	}
	var existing []string
	for _, dir := range unique(dirs) {
		if info, err := os.Stat(dir); err == nil && info.IsDir() {
			existing = append(existing, dir)
		}
	}
	return existing
}

// unique keeps the first absolute occurrence of each directory and drops
// entries that could not survive a PATH round trip.
func unique(dirs []string) []string {
	seen := make(map[string]bool, len(dirs))
	var out []string
	for _, dir := range dirs {
		if dir == "" || !filepath.IsAbs(dir) || strings.ContainsAny(dir, string(os.PathListSeparator)+"\x00\r\n") {
			continue
		}
		dir = filepath.Clean(dir)
		if !seen[dir] {
			seen[dir] = true
			out = append(out, dir)
		}
	}
	return out
}

func lookPath(dirs []string, binary string) string {
	for _, dir := range dirs {
		if candidate := filepath.Join(dir, binary); executable(candidate) {
			return candidate
		}
	}
	return ""
}

// executable follows symlinks (mise shims are links to mise) but keeps the
// link path itself as the command, since shims dispatch on their own name.
func executable(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0
}

func withoutKey(environ []string, key string) []string {
	out := make([]string, 0, len(environ))
	for _, entry := range environ {
		if !strings.HasPrefix(entry, key+"=") {
			out = append(out, entry)
		}
	}
	return out
}
