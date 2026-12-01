import copy
import os
import unittest

if __package__:
    from .simpy_reference import compare_results, fifo_reference, fixed_cases, seeded_case, validate
else:
    from simpy_reference import compare_results, fifo_reference, fixed_cases, seeded_case, validate


class FIFOReferenceTests(unittest.TestCase):
    def test_hand_calculated_single_server_includes_censored_wait_and_service(self):
        result = fifo_reference(fixed_cases()["boundary-backlog"])
        rows = result["outcomes"]
        self.assertEqual([(k, x["start_ms"], x["end_ms"], x["status"], x["wait_ms"]) for k, x in rows.items()], [
            ("A", 0, 4, "served", 0), ("B", 4, 7, "served", 3),
            ("C", 7, None, "in_service", 5), ("D", None, None, "waiting", 5),
            ("E", None, None, "not_arrived", None),
        ])
        summary = result["summary"]
        self.assertEqual((summary["queue_area_ms"], summary["busy_area_ms"]), (13, 12))
        self.assertEqual(summary["mean_queue"], 13 / 12)
        self.assertEqual(summary["utilization"], 1)

    def test_multiple_servers_and_existing_queue_at_simultaneous_releases(self):
        result = fifo_reference(fixed_cases()["same-time-two-servers"])
        self.assertEqual([result["outcomes"][k]["start_ms"] for k in "ABCD"], [0, 0, 3, 3])
        self.assertEqual([result["outcomes"][k]["end_ms"] for k in "ABCD"], [3, 3, 9, 5])
        self.assertEqual(result["summary"]["queue_area_ms"], 2)
        self.assertEqual(result["summary"]["busy_area_ms"], 14)
        self.assertEqual(result["summary"]["utilization"], 0.7)

    def test_zero_service_clears_at_same_tick_without_advancing_time(self):
        r = fifo_reference(fixed_cases()["zero-service"])
        self.assertEqual([r["outcomes"][k]["end_ms"] for k in ["first", "second"]], [0, 0])
        self.assertEqual((r["summary"]["served"], r["summary"]["in_service"], r["summary"]["waiting"]), (2, 1, 1))
        self.assertEqual((r["summary"]["queue_area_ms"], r["summary"]["busy_area_ms"]), (2, 3))

    def test_idle_time_empty_case_and_seeded_reproducibility(self):
        idle = fifo_reference(fixed_cases()["idle-intervals"])["summary"]
        self.assertEqual(idle["queue_area_ms"], 0)
        self.assertEqual(idle["utilization"], 5 / 60)
        empty = fifo_reference(fixed_cases()["empty"])["summary"]
        self.assertEqual(empty["total"], 0)
        self.assertEqual(empty["utilization"], 0)
        self.assertEqual(seeded_case(5), seeded_case(5))
        self.assertNotEqual(seeded_case(5), seeded_case(6))
        for seed in range(48):
            summary = fifo_reference(seeded_case(seed))["summary"]
            self.assertEqual(summary["total"], sum(summary[k] for k in ("served", "waiting", "in_service", "not_arrived")))
            self.assertLessEqual(summary["utilization"], 1)

    def test_rejects_out_of_scope_cases_and_comparator_detects_missing_fields(self):
        unsupported = fixed_cases()["boundary-backlog"]
        unsupported["jobs"][0]["patience_ms"] = 100
        with self.assertRaisesRegex(ValueError, "Abandonment"):
            fifo_reference(unsupported)
        unsupported["policy"] = "priority"
        with self.assertRaisesRegex(ValueError, "FIFO"):
            fifo_reference(unsupported)
        reference = fifo_reference(fixed_cases()["same-time-two-servers"])
        actual = {"outcomes": [{"id": id_, **row} for id_, row in reference["outcomes"].items()],
                  "summary": copy.copy(reference["summary"])}
        compare_results(reference, actual)
        actual["outcomes"][0]["end_ms"] = 4
        with self.assertRaisesRegex(AssertionError, "Customer A.end_ms"):
            compare_results(reference, actual)

    @unittest.skipUnless(os.environ.get("QUEUEWEAVE_BIN"), "Set QUEUEWEAVE_BIN to run the independent Go comparison.")
    def test_go_matches_all_fixed_and_seeded_reference_workloads(self):
        report = validate(os.environ["QUEUEWEAVE_BIN"])
        self.assertEqual(report["cases"], 53)
        self.assertEqual(report["mismatches"], 0)
        self.assertGreater(report["customers"], 1500)


if __name__ == "__main__":
    unittest.main()
