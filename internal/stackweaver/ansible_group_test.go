// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package stackweaver

import (
	"context"
	"reflect"
	"testing"
)

const groupDoc = `{"data":{"id":"g1","type":"ansible-groups","attributes":{"name":"web","description":"d2"}}}`

// TestGroupUpdateSendsOnlyGivenAttributes pins D9 at the client for groups.
func TestGroupUpdateSendsOnlyGivenAttributes(t *testing.T) {
	c, cs := newCaptureClient(t, groupDoc)
	if _, err := NewAnsibleGroupsService(c).Update(context.Background(), "g1", AnsibleGroupUpdateOptions{Description: strPtr("d2")}); err != nil {
		t.Fatal(err)
	}
	if got := cs.last(t); !reflect.DeepEqual(got, map[string]any{"description": "d2"}) {
		t.Errorf("attributes = %v, want only description", got)
	}
}
