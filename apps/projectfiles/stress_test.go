//go:build darwin || linux

package projectfiles

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// ALVA_FILE_STRESS=1 go test -race -count=1 -v -run '^TestDirectoryStress$' ./apps/projectfiles
func TestDirectoryStress(t *testing.T) {
	if os.Getenv("ALVA_FILE_STRESS") != "1" {
		t.Skip("opt-in 100k file workload")
	}
	require := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	require(err)
	dir := func(i int) string { return fmt.Sprintf("d%03d", i) }
	var dirs = []string{"."}
	start := time.Now()
	for i := range 100 {
		d := dir(i)
		dirs = append(dirs, d)
		folder := filepath.Join(root, d)
		require(os.Mkdir(folder, 0700))
		for n := range 1000 {
			require(os.WriteFile(filepath.Join(folder, fmt.Sprintf("F%04d.go", n)), nil, 0600))
		}
	}
	t.Log("100000 files created", time.Since(start))
	b, err := Open(root)
	require(err)
	defer b.Close()
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	start = time.Now()
	idx, err := b.Index(ctx)
	require(err)
	if !idx.Limited || len(idx.Entries) >= IndexNodes {
		t.Fatal("index budget")
	}
	t.Log("bounded index", len(idx.Entries), time.Since(start))
	var batches atomic.Int64
	hints := make(chan []string, 256)
	done := make(chan error, 1)
	go func() {
		done <- b.Watch(ctx, dirs, func(d []string) {
			batches.Add(1)
			select {
			case hints <- d:
			default:
			}
		})
	}()
	defer func() {
		stop()
		select {
		case err := <-done:
			if !errors.Is(err, context.Canceled) {
				t.Error(err)
			}
		case <-time.After(5 * time.Second):
			t.Error("monitor did not join")
		}
	}()
	wait := func(want string, probe bool) {
		t.Helper()
		deadline := time.After(6 * time.Second)
		for {
			select {
			case <-deadline:
				t.Fatal("missing native notification", want)
			case batch := <-hints:
				if slices.Contains(batch, want) {
					return
				}
			case <-time.After(50 * time.Millisecond):
				if probe {
					f, err := os.CreateTemp(root, "ready")
					require(err)
					require(f.Close())
					require(os.Remove(f.Name()))
				}
			}
		}
	}
	wait(".", true)
	start = time.Now()
	var wg sync.WaitGroup
	failures := make(chan error, 8)
	for worker := range 8 {
		wg.Go(func() {
			for n := range 250 {
				d := filepath.Join(root, dir(worker))
				a := filepath.Join(d, fmt.Sprintf("job%d.tmp", n))
				if e := os.WriteFile(a, []byte("changed"), 0600); e != nil {
					failures <- e
					return
				}
				if e := os.Rename(a, a+".done"); e != nil {
					failures <- e
					return
				}
				if e := os.Remove(a + ".done"); e != nil {
					failures <- e
					return
				}
			}
		})
	}
	var samples []time.Duration
	for i := range 30 {
		ts := time.Now()
		_, err = b.List(ctx, dir(i%8))
		require(err)
		samples = append(samples, time.Since(ts))
	}
	wg.Wait()
	close(failures)
	for e := range failures {
		require(e)
	}
	slices.Sort(samples)
	t.Logf("8 writers, 6000 mutations, 30 reads p50=%s p95=%s elapsed=%s", samples[15], samples[28], time.Since(start))
	for i := range 8 {
		list, e := b.List(ctx, dir(i))
		require(e)
		if len(list.Entries) != 1000 {
			t.Fatal("stale entries", i)
		}
	}
	start = time.Now()
	require(os.WriteFile(filepath.Join(root, dir(99), "marker"), nil, 0600))
	wait(dir(99), false)
	t.Log("native signal latency", time.Since(start), "batches", batches.Load())
	// A rename burst may produce thousands of kernel events. The settled
	// listing must contain only the final spelling, including case-only changes.
	start = time.Now()
	for i := range 1000 {
		base := filepath.Join(root, dir(90))
		require(os.Rename(filepath.Join(base, fmt.Sprintf("F%04d.go", i)), filepath.Join(base, fmt.Sprintf("f%04d.go", i))))
	}
	wait(dir(90), false)
	renamed, e := b.List(ctx, dir(90))
	require(e)
	if len(renamed.Entries) != 1000 {
		t.Fatal("rename count")
	}
	for i, entry := range renamed.Entries {
		if entry.Name != fmt.Sprintf("f%04d.go", i) {
			t.Fatal("rename mismatch", i)
		}
	}
	t.Log("1000 case-only renames verified", time.Since(start))
	// Only use a disposable repository with isolated Git configuration.
	repo := filepath.Join(root, "branch")
	require(os.Mkdir(repo, 0700))
	git := func(args ...string) {
		t.Helper()
		c := exec.CommandContext(ctx, "git", args...)
		c.Dir = repo
		c.Env = []string{"PATH=" + os.Getenv("PATH"), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "HOME=" + repo}
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, out)
		}
	}
	git("init", "-q", "-b", "one")
	commit := func() {
		git("add", "--all")
		git("-c", "user.name=Alva QA", "-c", "user.email=qa@example.invalid", "commit", "-qm", "fixture")
	}
	require(os.WriteFile(filepath.Join(repo, "first"), nil, 0600))
	commit()
	git("checkout", "-qb", "two")
	require(os.Rename(filepath.Join(repo, "first"), filepath.Join(repo, "second")))
	commit()
	for i := range 10 {
		branch, name := "one", "first"
		if i%2 == 1 {
			branch, name = "two", "second"
		}
		git("checkout", "-q", branch)
		list, e := b.List(ctx, "branch")
		require(e)
		if len(list.Entries) != 2 || list.Entries[1].Name != name {
			t.Fatal("wrong branch", i)
		}
	}
	for i := range 50 {
		d := filepath.Join(root, "volatile")
		require(os.Mkdir(d, 0700))
		require(os.WriteFile(filepath.Join(d, "item"), nil, 0600))
		list, e := b.List(ctx, "volatile")
		require(e)
		if len(list.Entries) != 1 {
			t.Fatal("recreation", i)
		}
		require(os.Remove(filepath.Join(d, "item")))
		require(os.Remove(d))
	}
	t.Log("10 Git checkouts and 50 remove/recreate cycles verified")
}

// A single wide directory exercises both the listing cap and the cold search
// path. No Git installation is needed in an isolated Linux runner.
func TestWideSearchStress(t *testing.T) {
	if os.Getenv("ALVA_FILE_STRESS") != "1" {
		t.Skip("opt-in wide search")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for i := range 100000 {
		if err := os.WriteFile(filepath.Join(root, fmt.Sprintf("entry%06d.txt", i)), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	b, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	ctx := t.Context()
	warm, err := b.Index(ctx)
	if err != nil || !warm.Limited {
		t.Fatal(err)
	}
	seen := make(map[string]bool)
	for _, e := range warm.Entries {
		seen[e.Path] = true
	}
	start := time.Now()
	index, err := b.SearchIndex(ctx)
	if err != nil || index.Limited || len(index.Entries) != 100000 {
		t.Fatalf("entries %d limited %v err %v", len(index.Entries), index.Limited, err)
	}
	t.Log("wide search index", len(index.Entries), time.Since(start))
	query := ""
	for i, e := range index.Entries {
		if e.Path != fmt.Sprintf("entry%06d.txt", i) {
			t.Fatal(i, e.Path)
		}
		if !seen[e.Path] {
			query = e.Path
		}
	}
	start = time.Now()
	hits := MatchContext(ctx, index, query)
	if len(hits) != 1 || hits[0].Path != query {
		t.Fatal("cold tail missing")
	}
	t.Log("uncached name", query, "lookup", time.Since(start))
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if results := MatchContext(canceled, index, "entry"); len(results) != 0 {
		t.Fatal("canceled query published results")
	}
}
