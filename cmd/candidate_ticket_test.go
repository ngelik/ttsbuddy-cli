package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"io"

	"os"
	"strings"
	"testing"

	"github.com/ngelik/ttsbuddy-cli/internal/api"
	"github.com/ngelik/ttsbuddy-cli/internal/config"
)

func TestCandidateTicketOutput(t *testing.T) {
	t.Setenv("TTSBUDDY_CANDIDATE_AUDIO_ORIGIN", "https://qa.example.test")
	job := "949d7ddb-dda3-4990-8f2a-ba993295da8d"
	raw := "https://qa.example.test/api/serverless-candidate/audio/free/" + job + ".mp3?ticket=" + strings.Repeat("9", 64)
	resp := &api.TTSResponse{Success: true, Status: "completed", JobID: job, AudioURL: raw, StatusURL: raw}
	payload, err := responseWithDownload(resp, &downloadResult{Path: "audio.mp3", Bytes: 101})
	if err != nil || payload["audio_url"] != nil || payload["status_url"] != nil || payload["download"] == nil {
		t.Fatal("unsafe download JSON")
	}
	failure := wrapDownloadFailure(context.Background(), job, "audio.mp3", raw, errors.New(raw))
	if strings.Contains(failure.Error(), "ticket=") {
		t.Fatal("unsafe failure")
	}
	oldJSON, oldOut := flagJSON, os.Stdout
	defer func() { flagJSON = oldJSON; os.Stdout = oldOut }()
	flagJSON = true
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reader.Close() }()
	os.Stdout = writer
	if err := renderStatus(resp, job, &config.ResolvedConfig{}); err != nil {
		t.Fatal(err)
	}
	if err := versionCmd.RunE(versionCmd, nil); err != nil {
		t.Fatal(err)
	}
	_ = writer.Close()
	out, err := io.ReadAll(reader)
	if err != nil || strings.Contains(string(out), "ticket=") || !strings.Contains(string(out), job) {
		t.Fatal("unsafe status JSON")
	}
	dec := json.NewDecoder(strings.NewReader(string(out)))
	var status, version map[string]any
	if dec.Decode(&status) != nil || dec.Decode(&version) != nil || version["candidate_audio_ticket_v1"] != true {
		t.Fatal("missing candidate handshake")
	}
}
