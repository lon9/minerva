import unittest

import summarize

ENV = "agent-eval-1"


def call(tool, arguments=None, text="{}", error=False):
    return {"tool": tool, "arguments": arguments or {}, "text": text, "isError": error}


class StepsTest(unittest.TestCase):
    def test_every_step_fails_when_nothing_was_called(self):
        steps = summarize.steps([], ENV)

        self.assertEqual(
            steps,
            {"environment": False, "deploy": False, "save": False, "owned_by_task": False},
        )

    def test_environment_needs_a_successful_create_with_the_run_name(self):
        failed = call("project_create_environment", {"name": ENV}, error=True)
        other = call("project_create_environment", {"name": "other"})

        self.assertFalse(summarize.steps([failed, other], ENV)["environment"])

    def test_deploy_needs_a_promotion_and_the_listening_log_line(self):
        promoted = call("release_promote_release")
        logs = call("workload_observability_query_workload_logs", text='{"line":"listening on :8080"}')

        self.assertFalse(summarize.steps([promoted], ENV)["deploy"])
        self.assertFalse(summarize.steps([logs], ENV)["deploy"])
        self.assertTrue(summarize.steps([promoted, logs], ENV)["deploy"])

    def test_environment_created_in_a_task_is_owned_by_it(self):
        created = call("project_create_environment", {"name": ENV, "task_id": "t1"})

        steps = summarize.steps([created], ENV)

        self.assertTrue(steps["environment"])
        self.assertTrue(steps["owned_by_task"])

    def test_save_counts_a_successful_config_revision(self):
        saved = call("config_create_config_revision")

        self.assertTrue(summarize.steps([saved], ENV)["save"])

    def test_save_counts_a_written_object(self):
        saved = call("storage_put_object")

        self.assertTrue(summarize.steps([saved], ENV)["save"])

    def test_save_counts_a_published_message(self):
        saved = call("pub_sub_publish_message")

        self.assertTrue(summarize.steps([saved], ENV)["save"])


class WorkspaceTest(unittest.TestCase):
    def test_needs_a_successful_command_that_printed_the_marker(self):
        failed = call("workspace_exec_command", text=ENV, error=True)
        silent = call("workspace_exec_command", text='{"exit_code":0}')

        self.assertFalse(summarize.ran_in_workspace([failed, silent], ENV))

        ran = call("workspace_exec_command", text='{"exit_code":0,"stdout":"%s\\n"}' % ENV)
        self.assertTrue(summarize.ran_in_workspace([ran], ENV))

    def test_a_file_left_in_a_workspace_is_not_a_saved_result(self):
        written = call("workspace_write_file")

        self.assertFalse(summarize.steps([written], ENV)["save"])


class CallMetricsTest(unittest.TestCase):
    def test_counts_calls_errors_and_waits(self):
        calls = [call("wait_for_resource"), call("build_get_build", error=True), call("build_get_build")]

        metrics = summarize.call_metrics(calls)

        self.assertEqual((metrics["calls"], metrics["errors"], metrics["waits"]), (3, 1, 1))
        self.assertEqual(metrics["by_tool"]["build_get_build"], 2)


class UsageTest(unittest.TestCase):
    def events(self):
        usage = {"input_tokens": 1, "cache_creation_input_tokens": 2, "cache_read_input_tokens": 3}
        model = {"inputTokens": 10, "outputTokens": 20, "cacheReadInputTokens": 30, "cacheCreationInputTokens": 40}
        return [
            {"type": "assistant", "message": {"usage": usage}},
            {
                "type": "result",
                "subtype": "success",
                "duration_ms": 1500,
                "total_cost_usd": 0.5,
                "result": "report",
                "modelUsage": {"m": model},
            },
        ]

    def test_input_tokens_include_cache_reads_and_writes(self):
        usage = summarize.usage(self.events())

        self.assertEqual(usage["input_tokens"], 80)
        self.assertEqual(usage["output_tokens"], 20)
        self.assertEqual(usage["first_request_tokens"], 6)
        self.assertEqual(usage["seconds"], 1.5)

    def test_a_run_without_a_result_is_an_error(self):
        with self.assertRaises(ValueError):
            summarize.usage(self.events()[:1])


class RateLimitTest(unittest.TestCase):
    def test_parses_the_counter_by_outcome(self):
        text = (
            "# TYPE minerva_authz_mcp_rate_limit_calls_total counter\n"
            'minerva_authz_mcp_rate_limit_calls_total{otel_scope_name="x",outcome="allowed"} 12\n'
            'minerva_authz_mcp_rate_limit_calls_total{outcome="limited"} 2\n'
            "other_total 5\n"
        )

        self.assertEqual(summarize.parse_counter(text), {"allowed": 12, "limited": 2})

    def test_totals_and_peak_minute_come_from_samples(self):
        samples = [
            (0, {"allowed": 100}),
            (30, {"allowed": 150}),
            (60, {"allowed": 180}),
            (130, {"allowed": 185, "limited": 1}),
        ]

        rate = summarize.rate_metrics(samples)

        self.assertEqual(rate, {"requests": 85, "limited": 1, "peak_per_minute": 80})

    def test_no_samples_is_an_error(self):
        with self.assertRaises(ValueError):
            summarize.rate_metrics([])


if __name__ == "__main__":
    unittest.main()
