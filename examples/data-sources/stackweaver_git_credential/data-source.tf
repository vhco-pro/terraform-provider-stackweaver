data "stackweaver_git_credential" "gitlab" {
  organization = "my-org-name"
  name         = "gitlab-modules"
}

output "gitlab_credential_workspaces" {
  value = data.stackweaver_git_credential.gitlab.workspace_ids
}
