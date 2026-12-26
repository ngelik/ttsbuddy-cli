package config

import (
	"path/filepath"
	"time"
)

// LastJob represents the most recently submitted job.
type LastJob struct {
	JobID     string    `json:"job_id"`
	Timestamp time.Time `json:"timestamp"`
}

// SaveLastJob persists the job ID for `ttsbuddy status` without arguments.
// Call only after the API has accepted the request and returned a job_id.
func SaveLastJob(jobID string) error {
	dir, err := ConfigDir()
	if err != nil {
		return err
	}

	return writeIndented(filepath.Join(dir, "last_job.json"), "last job", LastJob{jobID, time.Now().UTC()})
}

func LoadLastJob() (*LastJob, error) {
	var job LastJob
	err := readJSON("last_job.json", &job, "reading last job", "parsing last job")
	if err != nil || job.JobID == "" {
		return nil, err
	}
	return &job, nil
}
