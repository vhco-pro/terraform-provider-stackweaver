// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package stackweaver

// Native attributes of objects the provider otherwise manages through go-tfe (agent pools,
// organizations, projects, workspaces): the provider's native seam reads them with one GET and
// writes them with one PATCH that can also carry relationships.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
)

// ReadAttributes returns the attributes of the JSON:API resource a GET of path answers. Numbers
// decode as json.Number, so integers keep their exact value.
func (c *Client) ReadAttributes(ctx context.Context, path string) (map[string]any, error) {
	body, err := c.do(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, err
	}
	var doc struct {
		Data *struct {
			Attributes map[string]any `json:"attributes"`
		} `json:"data"`
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("stackweaver: decode json:api document: %w", err)
	}
	if doc.Data == nil {
		return nil, fmt.Errorf("stackweaver: GET %s answered no data member", path)
	}
	if doc.Data.Attributes == nil {
		return map[string]any{}, nil
	}
	return doc.Data.Attributes, nil
}

// PatchAttributes sends one JSON:API PATCH with attributes and any supplied relationships.
func (c *Client) PatchAttributes(ctx context.Context, path, resourceType string, attributes, relationships map[string]any) error {
	data := map[string]any{"type": resourceType, "attributes": attributes}
	if len(relationships) != 0 {
		data["relationships"] = relationships
	}
	body, err := json.Marshal(map[string]any{"data": data})
	if err != nil {
		return fmt.Errorf("stackweaver: encode json:api request: %w", err)
	}
	_, err = c.do(ctx, http.MethodPatch, path, body)
	return err
}
