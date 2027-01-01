# API naming rules

These rules keep every service's API the same shape. They are checked by
`pkg/protonaming` (a test over the compiled descriptors), so a new message that
breaks one fails CI.

| What | Rule | Example |
| --- | --- | --- |
| Identifier of a resource | `<resource>_id`, never a bare `id` | `Project.project_id`, `Topic.topic_id` |
| Parent / scope identifiers | `<parent>_id` | `project_id`, `environment_id`, `organization_id` |
| Creation / update time | `create_time`, `update_time` (`google.protobuf.Timestamp`) | not `created_at` / `updated_at` |
| Other points in time | `<event>_time`, the event as a noun or a bare verb | `delete_request_time`, `expire_time`, `start_time` / `end_time` |
| Update RPC | `Update<Resource>Request { <resource>_id, <Resource> resource, google.protobuf.FieldMask update_mask }` | `UpdateEnvironmentRequest` |
| Progress of a resource | `paas.common.v1.ResourceStatus status` (ADR-0136), not an enum of its own | `Topic.status` |
| Delete RPC | `Delete<Resource>Request { <parent>_id..., <resource>_id }`; a resource identified by its name (Bucket, ConfigRevision, registry repositories and tags) takes `<resource>_name` instead. Returns `Delete<Resource>Response`, which carries the deleted resource in a field when it is useful | `DeleteDatabaseRequest { project_id, environment_id, database_id }` |

A field the mask does not name keeps its stored value. A write-only value (API
key, client secret) is a field of the `resource` marked `[(paas.api.v1.input_only) = true]`:
the mask names it to replace it, and the server never returns it (the response
says whether one is set with a separate field such as `api_key_set`). A
confirmation that is not part of the resource (`confirm_archive_disable`) stays
a field of the request. `pkg/protonaming` checks these rules; the few
messages it exempts are listed in the test with the reason. Why these shapes:
[ADR-0184](../docs/adr/0184-public-names-follow-one-rule.md).

## CLI

Resource commands are plural nouns (`minerva projects list`) and also answer to
the singular (`minerva project list`). A scope flag names the resource it
selects: `--organization`, `--project`, `--environment`; each takes an id or a
name where the command can resolve one.

## Compatibility

minerva is pre-release: rename and renumber freely (see `AGENTS.md`). After the
first release, a rename is a breaking change for JSON clients (Console,
`-o json`, MCP).
