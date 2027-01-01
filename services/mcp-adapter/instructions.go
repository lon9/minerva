package mcpadapter

import "github.com/lon9/minerva/services/mcp-adapter/protomcp"

// tenantInstructions is what a tenant MCP client is told about this server
// (design doc agent-platform 4.3). It goes into the model's context on every
// turn, so keep it short.
const tenantInstructions = `minerva is a PaaS. Resources belong to a Project, and most also to one of its Environments: look both up (project_list_projects, project_list_environments) before creating anything, and do not change resources you were not asked about.

What to use:
- Temporary work: project_create_task, then pass its task_id to project_create_environment. Pass the same task_id when creating a Bucket, Secret, Topic, Subscription or CustomDomain for that work. The Task's Environments and those resources are deleted when it expires (24 hours by default) or is closed, so you need no delete tool to clean up. ServiceAccounts and image repositories are not cleaned up.
- Web apps and workers: build_trigger_build turns a Git source into an image; application_create_application, then release_create_release and release_promote_release deploy it. Code that is not in Git: build_create_source_upload.
- Showing the user a signed-in web app: a browser cannot open its URL. Tell them to run: minerva applications proxy <application> --project <project> --environment <environment>
- Commands that run once or on a schedule: job_create_job, job_run_job.
- Trying code out: workspace_create_workspace gives a disposable Linux container (images: workspace_list_workspace_images); after wait_for_resource use workspace_exec_command (short), workspace_start_exec and workspace_get_exec (long: poll with wait_seconds), workspace_write_file and workspace_read_file. The platform's images have no compiler: look in the Project's registry for a prepared one (registry_list_repositories, registry_list_tags; image = prefix + repository:tag) before choosing internet. It has no network unless created with internet, and is deleted when it expires. Never put a secret in a command line: it is recorded.
- Request-driven functions: function_create_function, function_create_function_version.
- State: database_*, kv_*, pub_sub_*, storage_*.
- Saving a result or report: storage_put_object into a bucket (storage_create_bucket without task_id, so it outlives the work). Objects up to 256 KiB; larger ones go through the S3 API.
- Settings: config_create_config_revision. Secret values cannot be read or written here: ask the user to add them, then reference them by name in a config (secret_refs).
- Access: roles, members and Workload Identity bindings cannot be granted here: ask the user to do it with the minerva CLI or Web Console.
- Logs and metrics: build_get_build_logs, workload_observability_query_workload_logs.

After creating or changing something that reports a status, call wait_for_resource instead of calling its get tool repeatedly. A new Environment's Namespace is prepared by the first creation in it, so that first creation can fail with "environment namespace is not ready" (UNAVAILABLE). This is expected: wait about 5 seconds and repeat the same call, up to 6 times. Waiting on the Environment itself does not help.

Tools that delete ask the client to confirm. If no person can answer, the confirmation is cancelled and nothing is deleted: do not retry, report what is left (what a Task owns is removed when it expires).

With read-only access, tools that change things are not listed.`

// Instructions is the MCP server description for audience; empty means none.
func Instructions(audience protomcp.Audience) string {
	if audience != protomcp.AudienceTenant {
		return ""
	}
	return tenantInstructions
}
