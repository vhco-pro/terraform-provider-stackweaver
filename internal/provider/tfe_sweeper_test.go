// Copyright IBM Corp. 2018, 2025
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"strings"
	"testing"

	"github.com/hashicorp/go-tfe"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// liveStackTests needs a live Stackweaver stack and TFE_TOKEN: TestAcc* build a client before the
// TF_ACC skip, and TestConfigureEnvOrganization reads TFE_TOKEN. `make test` skips the same set.
const liveStackTests = `^TestAcc|^TestConfigureEnvOrganization$`

func TestMain(m *testing.M) {
	// Stackweaver: without TF_ACC, skip the tests that need a live stack, so a plain
	// `go test ./...` (what the shared go-ci-action runs before tagging and on the tag) runs
	// every unit test and no acceptance test. An explicit -skip still wins.
	flag.Parse()
	if os.Getenv(resource.EnvTfAcc) == "" {
		if skip := flag.Lookup("test.skip"); skip != nil && skip.Value.String() == "" {
			if err := skip.Value.Set(liveStackTests); err != nil {
				log.Fatalf("setting -test.skip: %v", err)
			}
		}
	}
	resource.TestMain(m)
}

func getOrgSweeper(name string) *resource.Sweeper {
	return &resource.Sweeper{
		Name: name,
		F: func(ununsed string) error {
			tfeClient, err := getClientUsingEnv()
			if err != nil {
				return fmt.Errorf("Error getting client: %w", err)
			}

			ctx := context.TODO()
			orgList, err := tfeClient.Organizations.List(ctx, &tfe.OrganizationListOptions{})
			if err != nil {
				return fmt.Errorf("Error listing organizations: %w", err)
			}
			for _, org := range orgList.Items {
				log.Printf("[DEBUG] Testing if org %s starts with tst-terraform or named terraform-updated", org.Name)
				if strings.HasPrefix(org.Name, "tst-terraform") {
					log.Printf("[DEBUG] deleting org %s", org.Name)
					err = tfeClient.Organizations.Delete(ctx, org.Name)
					if err != nil {
						return fmt.Errorf("Error deleting organization %q %w", org.Name, err)
					}
				}
			}
			return nil
		},
	}
}

// Sweepers usually go along with the tests. In TF[CE]'s case everything depends on the organization,
// which means that if we delete it then all the other entities will  be deleted automatically.
func init() {
	resource.AddTestSweepers("org_sweeper", getOrgSweeper("org_sweeper"))
}
