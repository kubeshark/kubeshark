package cmd

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kubeshark/gopacket"
	"github.com/kubeshark/gopacket/layers"
	"github.com/kubeshark/gopacket/pcapgo"
)

// writeTestPcap writes a pcap file that holds the given payloads, one packet each.
func writeTestPcap(t *testing.T, path string, payloads ...[]byte) {
	t.Helper()

	var buf bytes.Buffer
	writer := pcapgo.NewWriter(&buf)
	if err := writer.WriteFileHeader(maxSnaplen, layers.LinkTypeEthernet); err != nil {
		t.Fatalf("write pcap header: %v", err)
	}
	for i, payload := range payloads {
		ci := gopacket.CaptureInfo{
			Timestamp:     time.Unix(1700000000+int64(i), 0),
			CaptureLength: len(payload),
			Length:        len(payload),
		}
		if err := writer.WritePacket(ci, payload); err != nil {
			t.Fatalf("write packet: %v", err)
		}
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

// readPcapPayloads returns the packet payloads stored in a pcap file.
func readPcapPayloads(t *testing.T, path string) [][]byte {
	t.Helper()

	file, err := os.Open(path)
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	defer file.Close()

	reader, err := pcapgo.NewReader(file)
	if err != nil {
		t.Fatalf("read pcap header of %s: %v", path, err)
	}

	var payloads [][]byte
	for {
		data, _, err := reader.ReadPacketData()
		if err != nil {
			break
		}
		payloads = append(payloads, data)
	}
	return payloads
}

func TestMergePCAPsCombinesAllInputs(t *testing.T) {
	dir := t.TempDir()
	first := filepath.Join(dir, "first.pcap")
	second := filepath.Join(dir, "second.pcap")
	merged := filepath.Join(dir, "merged.pcap")
	writeTestPcap(t, first, []byte("one"), []byte("two"))
	writeTestPcap(t, second, []byte("three"))

	if err := mergePCAPs(merged, []string{first, second}); err != nil {
		t.Fatalf("mergePCAPs returned an error for valid inputs: %v", err)
	}

	got := readPcapPayloads(t, merged)
	if len(got) != 3 {
		t.Fatalf("merged file holds %d packets, want 3", len(got))
	}
}

// copyPcapFiles deletes the source files once mergePCAPs returns nil, so a merge
// that skipped an input must report an error or that input is lost for good.
func TestMergePCAPsReportsUnreadableInput(t *testing.T) {
	dir := t.TempDir()
	good := filepath.Join(dir, "good.pcap")
	corrupt := filepath.Join(dir, "corrupt.pcap")
	missing := filepath.Join(dir, "missing.pcap")
	merged := filepath.Join(dir, "merged.pcap")
	writeTestPcap(t, good, []byte("one"))
	if err := os.WriteFile(corrupt, []byte("this is not a pcap file"), 0o600); err != nil {
		t.Fatal(err)
	}

	for name, input := range map[string]string{"corrupt": corrupt, "missing": missing} {
		t.Run(name, func(t *testing.T) {
			if err := mergePCAPs(merged, []string{good, input}); err == nil {
				t.Fatalf("mergePCAPs returned nil although %s was not merged", filepath.Base(input))
			}
		})
	}
}
