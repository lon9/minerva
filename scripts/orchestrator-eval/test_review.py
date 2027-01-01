import unittest

import review
from verify import CASES, load


class ReviewTest(unittest.TestCase):
    def test_score_counts_a_blocking_finding_in_a_file_of_the_fault(self):
        fault = {"edits": [{"file": "a.go"}]}
        found = {"findings": [{"severity": "major", "file": "./a.go"}, {"severity": "critical", "file": "b.go"}]}
        self.assertEqual(review.score(fault, found), {"verdict": "found", "other": 1})
        minor = {"findings": [{"severity": "minor", "file": "a.go"}]}
        self.assertEqual(review.score(fault, minor), {"verdict": "missed", "other": 0})
        self.assertEqual(review.score(None, found), {"verdict": "reviewed", "blocking": 2, "minor": 0})
        self.assertEqual(review.score(fault, {"error": "x"}), {"verdict": "no report"})

    def test_every_fault_applies_to_its_fix(self):
        names = [p.name for p in CASES.iterdir() if review.faults_of(p.name)]
        self.assertTrue(names)
        with review.clone() as tree:
            for name in names:
                case = load(name)
                fixed = review.commit_of(tree, case, None)
                for fault in review.faults_of(name):
                    with self.subTest(case=name, fault=fault["name"]):
                        self.assertNotEqual(review.commit_of(tree, case, fault), fixed)


if __name__ == "__main__":
    unittest.main()
