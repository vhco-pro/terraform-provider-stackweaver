resource "stackweaver_workspace" "app" {
  organization      = "my-org-name"
  name              = "app"
  working_directory = "cdktn.out/stacks/app"
}

# CDK Terrain generates the configuration from the code in infra/ before every plan.
resource "stackweaver_workspace_preparation" "app" {
  workspace_id = stackweaver_workspace.app.id
  tool         = "cdk-terrain"
  directory    = "infra"
}

# A command of your own runs in an OpenTofu run image of the organization.
resource "stackweaver_run_image" "generator" {
  organization = "my-org-name"
  name         = "generator"
  kind         = "tofu"
  image        = "registry.example.com/platform/generator:1"
}

resource "stackweaver_workspace_preparation" "custom" {
  workspace_id = stackweaver_workspace.app.id
  tool         = "custom"
  directory    = "infra"
  command      = "make synth"
  run_image_id = stackweaver_run_image.generator.id
}
