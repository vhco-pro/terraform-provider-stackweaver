data "stackweaver_ansible_workflow_job" "release" {
  id = "9a4c1e7b-3d6f-4a2e-8b5c-0f1d2e3a4b56"
}

output "passed_values" {
  value = {
    for step in data.stackweaver_ansible_workflow_job.release.node_jobs :
    step.identifier => step.received_artifact_names
  }
}
