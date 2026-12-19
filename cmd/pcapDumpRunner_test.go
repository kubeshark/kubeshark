package cmd

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestFilterPcapFiles_RejectsUnusableNames(t *testing.T) {
	files := []string{
		"worker-20260101-120000.pcap",
		"../escaped.pcap",
		"../../home/user/.bashrc",
		"sub/dir.pcap",
		"/etc/passwd",
		"",
		".",
		"..",
	}

	kept, errs := filterPcapFiles("worker-abc", files, nil)

	if len(kept) != 1 || kept[0] != "worker-20260101-120000.pcap" {
		t.Fatalf("Expected only the plain file name to survive, got %v", kept)
	}
	if len(errs) != len(files)-1 {
		t.Errorf("Expected %d rejection errors, got %d: %v", len(files)-1, len(errs), errs)
	}
}

func TestFilterPcapFiles_CutoffShortTimestamp(t *testing.T) {
	cutoff := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

	// Trailing segments shorter than the timestamp the filter slices out.
	kept, _ := filterPcapFiles("worker-abc", []string{"a-b", "worker-x"}, &cutoff)

	if len(kept) != 0 {
		t.Errorf("Expected no files to pass the cutoff, got %v", kept)
	}
}

func TestFilterPcapFiles_CutoffKeepsRecent(t *testing.T) {
	cutoff := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

	kept, _ := filterPcapFiles("worker-abc", []string{
		"worker-20251231-235959.pcap",
		"worker-20260102-010101.pcap",
	}, &cutoff)

	if len(kept) != 1 || kept[0] != "worker-20260102-010101.pcap" {
		t.Errorf("Expected only the file after the cutoff, got %v", kept)
	}
}

func TestIsPlainFileName(t *testing.T) {
	valid := []string{"a.pcap", "worker-20260101-120000.pcap", "..hidden", "a..b"}
	for _, name := range valid {
		if !isPlainFileName(name) {
			t.Errorf("Expected %q to be accepted", name)
		}
	}

	invalid := []string{"", ".", "..", "/abs.pcap", "a/b.pcap", "../b.pcap", "./b.pcap", "a/"}
	if runtime.GOOS == "windows" {
		invalid = append(invalid, "CON", "NUL", "nul.pcap", "COM1", "LPT1", "x:stream", `a\b.pcap`, `C:b.pcap`)
	}
	for _, name := range invalid {
		if isPlainFileName(name) {
			t.Errorf("Expected %q to be rejected", name)
		}
	}
}

func TestSecureDestPath_ConfinesToBase(t *testing.T) {
	base := t.TempDir()
	outside := t.TempDir()
	realBase, err := filepath.EvalSymlinks(base)
	if err != nil {
		t.Fatalf("Failed to resolve base: %v", err)
	}

	ok, err := secureDestPath(base, "data.pcap")
	if err != nil {
		t.Fatalf("Expected a plain name to resolve, got %v", err)
	}
	if want := filepath.Join(realBase, "data.pcap"); ok != want {
		t.Errorf("Expected %q, got %q", want, ok)
	}

	for _, dest := range []string{
		"../escaped.pcap",
		"../../escaped.pcap",
		filepath.Join(outside, "escaped.pcap"),
		"",
	} {
		if _, err := secureDestPath(base, dest); err == nil {
			t.Errorf("Expected %q to be rejected", dest)
		}
	}
}

func TestSecureDestPath_RejectsSymlinkEscape(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation on Windows requires elevated rights")
	}

	base := t.TempDir()
	outside := t.TempDir()

	if err := os.Symlink(outside, filepath.Join(base, "linkdir")); err != nil {
		t.Fatalf("Failed to create dir symlink: %v", err)
	}
	victim := filepath.Join(outside, "victim.pcap")
	if err := os.WriteFile(victim, []byte("original"), 0o600); err != nil {
		t.Fatalf("Failed to seed victim file: %v", err)
	}
	if err := os.Symlink(victim, filepath.Join(base, "linkfile.pcap")); err != nil {
		t.Fatalf("Failed to create file symlink: %v", err)
	}

	for _, dest := range []string{"linkdir/escaped.pcap", "linkfile.pcap"} {
		if _, err := secureDestPath(base, dest); err == nil {
			t.Errorf("Expected %q to be rejected", dest)
		}
	}
}

// A nil client suffices: the existing destination must be refused before any exec.
func TestCopyFileFromPod_KeepsExistingDest(t *testing.T) {
	dest := filepath.Join(t.TempDir(), ".bashrc")
	if err := os.WriteFile(dest, []byte("original"), 0o600); err != nil {
		t.Fatalf("Failed to seed existing file: %v", err)
	}

	err := copyFileFromPod(context.Background(), nil, nil, &PodFileInfo{}, ".bashrc", dest)
	if !errors.Is(err, os.ErrExist) {
		t.Fatalf("Expected an already-exists error, got %v", err)
	}
	if content, err := os.ReadFile(dest); err != nil || string(content) != "original" {
		t.Errorf("Existing file was modified: %q, err %v", content, err)
	}
}

func TestMergePCAPs_RefusesExistingOrSymlinkedOutput(t *testing.T) {
	dir := t.TempDir()
	victim := filepath.Join(dir, "victim")
	if err := os.WriteFile(victim, []byte("original"), 0o600); err != nil {
		t.Fatalf("Failed to seed victim file: %v", err)
	}
	target := filepath.Join(dir, "target")
	outputs := []string{victim}
	if runtime.GOOS != "windows" {
		link := filepath.Join(dir, "merged.pcap")
		if err := os.Symlink(target, link); err != nil {
			t.Fatalf("Failed to create symlink: %v", err)
		}
		outputs = append(outputs, link)
	}

	for _, out := range outputs {
		if err := mergePCAPs(out, nil); err == nil {
			t.Errorf("Expected merging into %q to be refused", out)
		}
	}
	if content, err := os.ReadFile(victim); err != nil || string(content) != "original" {
		t.Errorf("Victim file was modified: %q, err %v", content, err)
	}
	if _, err := os.Lstat(target); !os.IsNotExist(err) {
		t.Error("Merge followed the symlink and created its target")
	}
}

func TestCreateNoFollow_RefusesSymlinkedDest(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("O_NOFOLLOW is not available on Windows")
	}

	base := t.TempDir()
	outside := t.TempDir()
	victim := filepath.Join(outside, "victim.pcap")
	if err := os.WriteFile(victim, []byte("original"), 0o600); err != nil {
		t.Fatalf("Failed to seed victim file: %v", err)
	}
	link := filepath.Join(base, "link.pcap")
	if err := os.Symlink(victim, link); err != nil {
		t.Fatalf("Failed to create symlink: %v", err)
	}

	if f, err := createNoFollow(link); err == nil {
		f.Close()
		t.Fatal("Expected createNoFollow to refuse a symlinked destination")
	}
	if content, err := os.ReadFile(victim); err != nil || string(content) != "original" {
		t.Errorf("Victim file was modified: %q, err %v", content, err)
	}
}
