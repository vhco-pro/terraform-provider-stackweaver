// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package stackweaver

import (
	"context"
	"testing"
)

const playbookWithSnapshotCommit = `{"data":{"id":"pb1","type":"ansible-playbooks","attributes":{
  "name":"pb","cached-commit":"abc123","cached-commit-subject":"Add ping play",
  "cached-commit-author":"Ada Lovelace","snapshot-current":true}}}`

const jobWithSourceCommit = `{"data":{"id":"j1","type":"ansible-jobs","attributes":{
  "status":"successful","source-commit":"abc123"}}}`

func TestPlaybookReadDecodesSnapshotCommit(t *testing.T) {
	c, _ := newCaptureClient(t, playbookWithSnapshotCommit)
	got, err := c.AnsiblePlaybooks.Read(context.Background(), "pb1")
	if err != nil {
		t.Fatal(err)
	}
	if got.CachedCommitSubject != "Add ping play" || got.CachedCommitAuthor != "Ada Lovelace" || !got.SnapshotCurrent {
		t.Errorf("playbook = %+v, want the snapshot commit subject, author and snapshot-current", got)
	}
}

func TestJobReadDecodesSourceCommit(t *testing.T) {
	c, _ := newCaptureClient(t, jobWithSourceCommit)
	got, err := NewAnsibleJobsService(c).Read(context.Background(), "j1")
	if err != nil {
		t.Fatal(err)
	}
	if got.SourceCommit != "abc123" {
		t.Errorf("source commit = %q, want abc123", got.SourceCommit)
	}
}
