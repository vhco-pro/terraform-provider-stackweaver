variable "gitlab_token" {
  type      = string
  sensitive = true
}

resource "stackweaver_project" "platform" {
  organization = "my-org-name"
  name         = "platform"
}

# An HTTPS token for one group of a self-hosted GitLab, granted to a project.
resource "stackweaver_git_credential" "gitlab" {
  organization = "my-org-name"
  name         = "gitlab-modules"
  kind         = "https-token"
  host         = "gitlab.example.com"
  path_prefix  = "platform/modules"
  username     = "oauth2"
  token        = var.gitlab_token
  project_ids  = [stackweaver_project.platform.id]
}

# A GitHub App credential for one GitHub organization, granted to every workspace:
#
# data "stackweaver_vcs_connection" "github" {
#   organization = "my-org-name"
#   vcs_provider = "github"
#   account_name = "acme"
# }
#
# resource "stackweaver_git_credential" "github" {
#   organization      = "my-org-name"
#   name              = "github-acme"
#   kind              = "github-app"
#   path_prefix       = "acme"
#   vcs_connection_id = data.stackweaver_vcs_connection.github.id
#   global            = true
# }
