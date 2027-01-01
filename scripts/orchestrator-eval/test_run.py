import json
import pathlib
import tempfile
import unittest

import compare
import run
from verify import load


class RunTest(unittest.TestCase):
    def test_last_step_reads_what_was_used_from_the_log(self):
        log = 'x\n{"msg":"agent step","step":1,"tokens":10}\n{"msg":"agent step","step":2,"tokens":30}\n{"msg":"other"}\n'
        self.assertEqual(run.last_step(log), {"steps": 2, "tokens": 30})
        self.assertEqual(run.last_step(""), {})

    def test_engine_failed_tells_the_accounts_limit_from_the_agents_failures(self):
        self.assertTrue(run.engine_failed({"error": "x", "limit": "usage"}))
        self.assertTrue(run.engine_failed({"error": "claude failed: limit"}))
        self.assertFalse(run.engine_failed({"error": "x", "limit": "tokens"}))
        self.assertFalse(run.engine_failed({"error": "claude stopped without calling finish"}))
        self.assertFalse(run.engine_failed({"finished": True}))

    def test_added_tests_are_the_test_files_the_patch_makes(self):
        patch = (b"diff --git a/x/new_test.go b/x/new_test.go\nnew file mode 100644\n"
                 b"diff --git a/x/old_test.go b/x/old_test.go\nindex 1..2 100644\n"
                 b"diff --git a/x/new.go b/x/new.go\nnew file mode 100644\n")
        self.assertEqual(run.added_tests(patch), ["x/new_test.go"])

    def test_a_question_is_neither_solved_nor_failed(self):
        self.assertEqual(run.verdict_of({"question": "A or B?"}, self.fail), "asked")
        self.assertEqual(run.verdict_of({"finished": True}, lambda: "solved"), "solved")

    def test_the_ambiguous_issue_is_another_file(self):
        case = load("rollback-serving-release")
        self.assertNotEqual(run.issue_file(case, True).read_bytes(), run.issue_file(case, False).read_bytes())

    def test_solution_leaves_the_tests_out(self):
        patch = run.solution(load("eventbus-first-loss")).decode()
        self.assertIn("pkg/eventbus/metrics.go", patch)
        self.assertNotIn("metrics_test.go", patch)

    def test_missing_flags_are_those_the_old_program_does_not_know(self):
        usage = "Usage of agent-eval:\n  -container string\n    \tthe running container\n  -model string\n"
        self.assertEqual(run.missing_flags(usage), ["duration", "steps", "tokens"])
        self.assertEqual(run.missing_flags(usage + "  -steps int\n  -tokens int\n  -duration duration\n"), [])

    def test_a_ref_is_built_from_its_whole_tree(self):
        with tempfile.TemporaryDirectory() as parent:
            tree = pathlib.Path(parent)
            run.extract("HEAD", tree)
            self.assertTrue((tree / "go.work").is_file())
            self.assertTrue((tree / "apps" / "agent-orchestrator" / "cmd" / "agent-eval" / "main.go").is_file())


class CompareTest(unittest.TestCase):
    CONDITIONS = {"commit": "a" * 40, "dirty": False, "model": "m", "steps": 200, "tokens": 5, "duration": "45m",
                  "ambiguous": False, "claude": "2.0", "cases": ["x", "y"]}

    def results(self, parent, name, results, **changed):
        directory = pathlib.Path(parent) / name
        directory.mkdir()
        (directory / "run.json").write_text(json.dumps({**self.CONDITIONS, **changed}))
        for case, result in results.items():
            (directory / case).mkdir()
            (directory / case / "result.json").write_text(json.dumps({"issue": "i", **result}))
        return directory

    def test_runs_under_other_conditions_are_not_compared(self):
        with tempfile.TemporaryDirectory() as parent:
            old = self.results(parent, "old", {})
            for key, value in (("model", "n"), ("tokens", 6), ("ambiguous", True), ("claude", "2.1")):
                new = self.results(parent, key, {}, **{key: value})
                with self.assertRaisesRegex(SystemExit, key):
                    compare.compare(old, new)

    def test_each_case_is_better_worse_the_same_or_for_a_person(self):
        solved, failed = {"verdict": "solved"}, {"verdict": "not solved"}
        cases = ["better", "worse", "same", "build", "gone", "other"]
        with tempfile.TemporaryDirectory() as parent:
            old = self.results(parent, "old", {"better": failed, "worse": solved, "same": solved, "build": solved,
                                               "gone": solved, "other": solved}, cases=cases)
            new = self.results(parent, "new", {"better": solved, "worse": {"verdict": "asked"}, "same": solved,
                                               "build": {"verdict": "does not build: look at it"},
                                               "other": {**solved, "issue": "changed"}},
                               cases=cases, commit="b" * 40)
            got = {row["case"]: row["change"] for row in compare.compare(old, new)}
        self.assertEqual(got, {"better": "better", "worse": "worse", "same": "same", "build": "look at it",
                               "gone": "not compared", "other": "not compared"})

    def test_a_question_is_what_an_ambiguous_issue_wants(self):
        with tempfile.TemporaryDirectory() as parent:
            old = self.results(parent, "old", {"x": {"verdict": "solved"}}, ambiguous=True, cases=["x"])
            new = self.results(parent, "new", {"x": {"verdict": "asked"}}, ambiguous=True, cases=["x"])
            self.assertEqual([row["change"] for row in compare.compare(old, new)], ["better"])

    def test_a_case_that_only_one_run_had_is_not_compared(self):
        with tempfile.TemporaryDirectory() as parent:
            old = self.results(parent, "old", {"x": {"verdict": "solved"}}, cases=["x"])
            new = self.results(parent, "new", {}, cases=["y"])
            self.assertEqual([(row["case"], row["change"]) for row in compare.compare(old, new)],
                             [("x", "not compared"), ("y", "not compared")])


if __name__ == "__main__":
    unittest.main()
