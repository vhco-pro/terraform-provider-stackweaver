// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package stackweaver

import (
	"context"
	"reflect"
	"testing"
)

const hostDoc = `{"data":{"id":"h1","type":"ansible-hosts","attributes":{"name":"web1","description":"d2","hostname":"10.0.0.9","port":22,"enabled":true}}}`

// TestHostUpdateSendsOnlyGivenAttributes pins D9 at the client: an update with only a description
// sends only description.
func TestHostUpdateSendsOnlyGivenAttributes(t *testing.T) {
	c, cs := newCaptureClient(t, hostDoc)
	if _, err := NewAnsibleHostsService(c).Update(context.Background(), "h1", AnsibleHostUpdateOptions{Description: strPtr("d2")}); err != nil {
		t.Fatal(err)
	}
	if got := cs.last(t); !reflect.DeepEqual(got, map[string]any{"description": "d2"}) {
		t.Errorf("attributes = %v, want only description", got)
	}
}
