"""Local-only safety checks for browser journey orchestration."""

import base64
import json
import os
import socket
import subprocess
import sys
import tempfile
import unittest
from contextlib import ExitStack
from pathlib import Path
from unittest.mock import Mock, patch

import run_gherkin_e2e as runner
import process_owner
from process_owner import ProcessTree


class JourneyRunnerTests(unittest.TestCase):
    def setUp(self) -> None:
        temporary = self.enterContext(tempfile.TemporaryDirectory())
        self.root = Path(temporary)

    def test_environment_discards_inherited_delivery_and_credentials(self) -> None:
        unsafe = {
            "GOFLAGS": "-tags=e2e",
            "GOENV": "synthetic-go-env",
            "MAILTRAP_TOKEN": "synthetic",
            "MAILTRAP_SANDBOX_TOKEN": "synthetic",
            "SWEEGO_PROVIDER": "synthetic",
            "SWEEGO_BASE_URL": "https://unsafe.invalid",
            "GOOGLE_APPLICATION_CREDENTIALS": "synthetic",
            "LAST_ORDERS_FIREBASE_CREDENTIALS_JSON": "synthetic",
            "WEB_PUSH_VAPID_PRIVATE_KEY": "synthetic",
            "NODE_OPTIONS": "synthetic",
            "LAST_ORDERS_RESET_DB": "true",
            "LANDLORD_INTERNAL_URL": "https://unsafe.invalid",
        }
        with patch.dict(os.environ, unsafe):
            env = runner._environment()
            clock_env = runner._environment(application_time=True)
        self.assertTrue((set(unsafe) - {"GOFLAGS", "GOENV"}).isdisjoint(env))
        self.assertEqual(env["GOFLAGS"], "")
        self.assertEqual(env["GOENV"], "off")
        self.assertNotIn("LAST_ORDERS_E2E_INITIAL_TIME", env)
        self.assertEqual(env["ENABLE_ADMIN_DELETE_REQUESTS"], "false")
        self.assertEqual(env["ADMIN_DELETE_DRY_RUN"], "true")
        self.assertEqual(
            clock_env["LAST_ORDERS_E2E_CLOCK_ADDR"], runner.CLOCK_CONTROL_ADDR
        )
        self.assertEqual(clock_env["E2E_CLOCK_URL"], runner.CLOCK_CONTROL_URL)
        runner._validate_environment(env)
        runner._validate_environment(clock_env, application_time=True)

    def test_application_time_validation_does_not_regenerate_environment(self) -> None:
        env = runner._environment(application_time=True)
        with patch.object(
            runner,
            "_environment",
            side_effect=AssertionError("validation must not regenerate initial time"),
        ):
            runner._validate_environment(env, application_time=True)

    def test_application_time_validation_requires_an_offset_instant(self) -> None:
        env = runner._environment(application_time=True)
        for initial_time in ("invalid", "2026-11-18T12:00:00"):
            with self.subTest(initial_time=initial_time):
                candidate = {**env, "LAST_ORDERS_E2E_INITIAL_TIME": initial_time}
                with self.assertRaisesRegex(
                    RuntimeError, "LAST_ORDERS_E2E_INITIAL_TIME"
                ):
                    runner._validate_environment(candidate, application_time=True)

    def test_unsafe_effective_configuration_is_rejected(self) -> None:
        for key, value in (
            ("GOOGLE_CLOUD_PROJECT", "not-demo"),
            ("FIREBASE_AUTH_PROJECT_ID", "not-demo"),
            ("FIRESTORE_EMULATOR_HOST", "remote.invalid:8080"),
            ("FIREBASE_AUTH_EMULATOR_HOST", "remote.invalid:9099"),
            ("VITE_LAST_ORDERS_API_BASE_URL", "https://unsafe.invalid"),
            ("ENABLE_ADMIN_DELETE_REQUESTS", "true"),
            ("ADMIN_DELETE_DRY_RUN", "false"),
            ("SWEEGO_PROVIDER", "synthetic"),
            ("GOOGLE_APPLICATION_CREDENTIALS", "synthetic"),
        ):
            with self.subTest(key=key), self.assertRaises(RuntimeError):
                runner._validate_environment({**runner._environment(), key: value})

    def test_push_uses_one_stable_test_public_key_without_private_credentials(self) -> None:
        with patch.object(runner, "E2E_DIR", self.root), patch.object(
            runner, "_preflight"
        ) as preflight, patch.object(runner, "_discover"), patch.object(
            runner, "_run_group", return_value=0
        ):
            self.assertEqual(runner.main(["--group", "frontend"]), 0)
            self.assertEqual(runner.main(["--group", "frontend"]), 0)
        env: dict[str, str] = preflight.call_args_list[0].args[1]
        next_env: dict[str, str] = preflight.call_args_list[1].args[1]
        public_key = env["VITE_WEB_PUSH_PUBLIC_KEY"]
        decoded = base64.urlsafe_b64decode(public_key + "=" * (-len(public_key) % 4))
        self.assertEqual(env["VITE_ENABLE_WEB_PUSH"], "true")
        self.assertEqual(public_key, next_env["VITE_WEB_PUSH_PUBLIC_KEY"])
        self.assertEqual(len(decoded), 65)
        self.assertEqual(decoded[0], 4)
        self.assertNotIn("WEB_PUSH_VAPID_PRIVATE_KEY", env)

    def test_occupied_port_is_rejected_without_stopping_listener(self) -> None:
        for reuse in (False, True):
            with self.subTest(reuse=reuse), socket.socket() as listener:
                if reuse:
                    listener.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
                listener.bind(("127.0.0.1", 0))
                listener.listen()
                with self.assertRaisesRegex(RuntimeError, "unavailable"):
                    runner._require_free_ports((listener.getsockname()[1],))
                self.assertGreater(listener.fileno(), 0)

    @unittest.skipUnless(socket.has_ipv6, "IPv6 is unavailable")
    def test_dual_stack_listener_is_rejected_by_ipv4_port_preflight(self) -> None:
        with socket.socket(socket.AF_INET6, socket.SOCK_STREAM) as listener:
            listener.setsockopt(socket.IPPROTO_IPV6, socket.IPV6_V6ONLY, 0)
            listener.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
            listener.bind(("::", 0))
            listener.listen()
            port = listener.getsockname()[1]

            with socket.create_connection(("127.0.0.1", port), timeout=1):
                with self.assertRaisesRegex(RuntimeError, "unavailable"):
                    runner._require_free_ports((port,))

    def test_frontend_builds_and_launches_backend(self) -> None:
        with patch.object(runner, "E2E_DIR", self.root), patch.object(
            runner, "_preflight"
        ), patch.object(runner, "_discover"), patch.object(
            runner, "_build_backend", return_value=self.root / "last-orders"
        ) as build, patch.object(
            runner, "_run_group", return_value=0
        ) as group:
            self.assertEqual(runner.main(["--group", "frontend"]), 0)
        build.assert_called_once()
        self.assertEqual(group.call_args.args[0], "frontend")
        self.assertEqual(group.call_args.args[1], self.root / "last-orders")

    def test_default_runs_only_safe_groups_with_different_state_paths(self) -> None:
        def build_command(command: list[str], cwd: Path, env: dict[str, str]) -> int:
            output_index = command.index("-o") + 1
            Path(command[output_index]).touch()
            return 0

        with patch.object(runner, "E2E_DIR", self.root), patch.object(
            runner, "_preflight"
        ), patch.object(runner, "_discover") as discovery, patch.object(
            runner, "_tool", return_value="go"
        ), patch.object(
            runner, "_run_command", side_effect=build_command
        ) as build, patch.object(
            runner, "_run_group", side_effect=[2, 0]
        ) as group:
            self.assertEqual(runner.main([]), 2)
        build.assert_called_once()
        self.assertNotIn("-tags=e2e", build.call_args.args[0])
        self.assertEqual(build.call_args.args[2]["GOFLAGS"], "")
        self.assertEqual(build.call_args.args[2]["GOENV"], "off")
        self.assertEqual(
            [call.args[0] for call in group.call_args_list],
            ["frontend", "last-orders"],
        )
        self.assertNotEqual(
            group.call_args_list[0].args[2], group.call_args_list[1].args[2]
        )
        self.assertEqual(discovery.call_count, 2)

    def test_all_groups_is_an_explicit_opt_in_to_account_deletion(self) -> None:
        with patch.object(runner, "E2E_DIR", self.root), patch.object(
            runner, "_preflight"
        ), patch.object(runner, "_discover"), patch.object(
            runner, "_build_backend", return_value=self.root / "last-orders"
        ), patch.object(runner, "_run_group", return_value=0) as group:
            self.assertEqual(runner.main(["--group", "all"]), 0)
        self.assertEqual(
            [call.args[0] for call in group.call_args_list],
            ["frontend", "last-orders", "account-deletion"],
        )

    def test_application_time_mode_selects_tagged_scenarios_with_fresh_state(
        self,
    ) -> None:
        selections = ("features/application-time.feature:5",)
        with patch.object(runner, "E2E_DIR", self.root), patch.object(
            runner, "_preflight"
        ) as preflight, patch.object(
            runner, "_discover", return_value=selections
        ) as discovery, patch.object(
            runner, "_build_backend", return_value=self.root / "last-orders"
        ) as build, patch.object(
            runner, "_run_group", return_value=0
        ) as run_group:
            self.assertEqual(
                runner.main(["--group", "last-orders", "--application-time"]), 0
            )

        self.assertTrue(preflight.call_args.args[1].get("LAST_ORDERS_E2E_INITIAL_TIME"))
        build.assert_called_once()
        self.assertTrue(build.call_args.args[2])
        self.assertTrue(discovery.call_args.args[4])
        self.assertEqual(run_group.call_args.args[5], selections[0])
        self.assertTrue(run_group.call_args.args[6])

    def test_application_time_processing_floor_uses_london_date_lookback(self) -> None:
        instant = "2026-06-30T23:30:00Z"
        self.assertEqual(
            runner._polls_since(
                {"LAST_ORDERS_E2E_INITIAL_TIME": instant}, application_time=True
            ),
            "2026-06-30",
        )

    def test_application_time_backend_build_uses_e2e_tag(self) -> None:
        def build_command(command: list[str], cwd: Path, env: dict[str, str]) -> int:
            Path(command[command.index("-o") + 1]).touch()
            return 0

        with patch.object(runner, "_tool", return_value="go"), patch.object(
            runner, "_run_command", side_effect=build_command
        ) as build:
            runner._build_backend(self.root, runner._environment(True), True)

        self.assertIn("-tags=e2e", build.call_args.args[0])

    def test_application_time_startup_must_echo_initial_time_and_processing_floor(
        self,
    ) -> None:
        path = self.root / "backend.jsonl"
        initial_time = "2026-06-30T23:30:00Z"
        records = [
            {
                "msg": "firestore emulator enabled",
                "project_id": runner.EMULATOR_PROJECT,
                "firestore_emulator_host": "127.0.0.1:8080",
            },
            {
                "msg": "dummy email client enabled; no Mailtrap or Sweego requests will be made"
            },
            {"msg": "push client selected", "client": "dummy"},
            {
                "msg": "e2e application clock enabled",
                "initial_instant": initial_time,
                "control_addr": runner.CLOCK_CONTROL_ADDR,
            },
            {"msg": "listener scope resolved", "polls_since": "2026-06-30"},
        ]
        path.write_text(
            "".join(json.dumps(record) + "\n" for record in records),
            encoding="utf-8",
        )
        runner._verify_backend_startup(path, True, initial_time, "2026-06-30")

        records[3]["initial_instant"] = "2026-06-30T12:00:00Z"
        path.write_text(
            "".join(json.dumps(record) + "\n" for record in records),
            encoding="utf-8",
        )
        with self.assertRaisesRegex(RuntimeError, "safety evidence"):
            runner._verify_backend_startup(path, True, initial_time, "2026-06-30")

    def test_scenario_lifecycle_runs_each_selected_scenario_with_fresh_state(self) -> None:
        selections = ("features/first.feature:5", "features/second.feature:9")
        scratch_paths: list[Path] = []

        def run_scenario(*args: object) -> int:
            scratch_path = args[2]
            if scratch_paths:
                self.assertFalse(scratch_paths[-1].exists())
            scratch_paths.append(scratch_path)
            return 0

        with patch.object(runner, "E2E_DIR", self.root), patch.object(
            runner, "_preflight"
        ), patch.object(runner, "_discover", return_value=selections), patch.object(
            runner, "_build_backend", return_value=self.root / "last-orders"
        ), patch.object(runner, "_run_group", side_effect=run_scenario) as run_group:
            self.assertEqual(
                runner.main(
                    [
                        "--group",
                        "last-orders",
                        "--lifecycle",
                        "scenario",
                        "--name",
                        "selected journeys",
                    ]
                ),
                0,
            )

        self.assertEqual(
            [call.args[5] for call in run_group.call_args_list], list(selections)
        )
        self.assertEqual(len({call.args[2] for call in run_group.call_args_list}), 2)
        self.assertEqual(len({call.args[3] for call in run_group.call_args_list}), 2)

    def test_failed_backend_build_fails_before_services(self) -> None:
        with patch.object(runner, "_tool", return_value="go"), patch.object(
            runner, "_run_command", return_value=1
        ), self.assertRaisesRegex(RuntimeError, "build failed"):
            runner._build_backend(self.root, runner._environment())

    def test_missing_go_is_not_a_skip(self) -> None:
        def tool(name: str) -> str:
            if name == "go":
                raise FileNotFoundError("go missing")
            return name

        with patch.object(runner, "_tool", side_effect=tool), patch.object(
            runner, "_find_firebase"
        ), patch.object(Path, "is_file", return_value=True), self.assertRaisesRegex(
            FileNotFoundError, "go missing"
        ):
            runner._preflight(("last-orders",), runner._environment())

    def test_discovery_uses_tag_and_rejects_empty_group(self) -> None:
        (self.root / "discovery.json").write_text("[]", encoding="utf-8")
        with patch.object(runner, "_tool", return_value="node"), patch.object(
            runner, "_run_command", return_value=0
        ) as command, self.assertRaisesRegex(RuntimeError, "No scenarios"):
            runner._discover("last-orders", runner._environment(), self.root)
        arguments = command.call_args.args[0]
        self.assertIn("@last_orders", arguments[arguments.index("--tags") + 1])
        self.assertIn("not @application_time", arguments[arguments.index("--tags") + 1])
        self.assertIn("--dry-run", arguments)

    def test_application_time_tag_is_excluded_from_ordinary_backend_runs(self) -> None:
        self.assertEqual(
            runner._scenario_tags("last-orders", False),
            "(@last_orders) and not @application_time and not @account_deletion",
        )
        self.assertEqual(
            runner._scenario_tags("last-orders", True),
            "(@last_orders) and @application_time",
        )

    def test_discovery_returns_location_for_each_selected_scenario(self) -> None:
        (self.root / "discovery.json").write_text(
            json.dumps(
                [
                    {
                        "uri": r"features\first.feature",
                        "elements": [
                            {"keyword": "Background", "line": 2},
                            {"keyword": "Scenario", "line": 5},
                            {"keyword": "Scenario Outline", "line": 9},
                        ],
                    }
                ]
            ),
            encoding="utf-8",
        )
        with patch.object(runner, "_tool", return_value="node"), patch.object(
            runner, "_run_command", return_value=0
        ):
            scenarios = runner._discover(
                "last-orders", runner._environment(), self.root
            )

        self.assertEqual(
            scenarios,
            ("features/first.feature:5", "features/first.feature:9"),
        )

    def test_scenario_lifecycle_continues_after_a_cucumber_failure(self) -> None:
        selections = ("features/first.feature:5", "features/second.feature:9")
        with patch.object(runner, "E2E_DIR", self.root), patch.object(
            runner, "_preflight"
        ), patch.object(runner, "_discover", return_value=selections), patch.object(
            runner, "_build_backend", return_value=self.root / "last-orders"
        ), patch.object(runner, "_run_group", side_effect=[1, 0]) as run_group:
            self.assertEqual(
                runner.main(["--group", "last-orders", "--lifecycle", "scenario"]),
                1,
            )

        self.assertEqual(run_group.call_count, 2)
        self.assertNotEqual(
            run_group.call_args_list[0].args[2], run_group.call_args_list[1].args[2]
        )

    def test_scenario_lifecycle_stops_after_a_startup_error(self) -> None:
        selections = ("features/first.feature:5", "features/second.feature:9")
        with patch.object(runner, "E2E_DIR", self.root), patch.object(
            runner, "_preflight"
        ), patch.object(runner, "_discover", return_value=selections), patch.object(
            runner, "_build_backend", return_value=self.root / "last-orders"
        ), patch.object(
            runner, "_run_group", side_effect=RuntimeError("scenario failure")
        ) as run_group:
            with self.assertRaisesRegex(RuntimeError, "scenario failure"):
                runner.main(
                    ["--group", "last-orders", "--lifecycle", "scenario"]
                )

        run_group.assert_called_once()
        self.assertEqual(run_group.call_args.args[5], selections[0])

    def test_startup_evidence_rejects_provider_or_missing_record(self) -> None:
        path = self.root / "backend.jsonl"
        path.write_text(
            json.dumps({"msg": "firestore production enabled"}) + "\n", encoding="utf-8"
        )
        with self.assertRaisesRegex(RuntimeError, "safety evidence"):
            runner._verify_backend_startup(path)

    def test_malformed_complete_backend_record_is_not_ignored(self) -> None:
        path = self.root / "backend.jsonl"
        path.write_text("not-json\n", encoding="utf-8")
        with self.assertRaises(json.JSONDecodeError):
            runner._verify_backend_startup(path)

    def test_early_backend_exit_stops_waiting_immediately(self) -> None:
        backend = Mock()
        backend.process.poll.return_value = 7
        backend.process.returncode = 7
        with self.assertRaisesRegex(RuntimeError, "Last Orders exited"):
            runner._wait_for_url(runner.BACKEND_URL, {"Last Orders": backend})

    def test_readiness_has_bounded_timeout(self) -> None:
        with patch.object(
            runner.time, "monotonic", side_effect=[0, 61]
        ), self.assertRaises(TimeoutError):
            runner._wait_for_url(runner.BACKEND_URL, {})

    def test_command_timeout_still_stops_owned_process(self) -> None:
        owner = Mock()
        with patch.object(runner, "ProcessTree", return_value=owner), patch.object(
            runner.time, "monotonic", side_effect=[0, 901]
        ), self.assertRaises(TimeoutError):
            runner._run_command(["synthetic"], self.root, runner._environment())
        owner.stop.assert_called_once()

    def test_cleanup_order_and_failure_are_preserved(self) -> None:
        stopped = []
        emulators = Mock()
        emulators.stop.side_effect = lambda: stopped.append("emulators")
        backend = Mock()

        def fail() -> None:
            stopped.append("backend")
            raise OSError("synthetic cleanup failure")

        backend.stop.side_effect = fail
        with patch.object(runner, "_require_free_ports"), self.assertRaisesRegex(
            RuntimeError, "cleanup failure"
        ):
            runner._stop_services({"emulators": emulators, "backend": backend}, ())
        self.assertEqual(stopped, ["backend", "emulators"])

    @unittest.skipUnless(sys.platform == "linux", "Linux TCP port reuse regression")
    def test_cleanup_accepts_closed_service_with_completed_connection(self) -> None:
        with socket.socket() as listener:
            listener.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
            listener.bind(("127.0.0.1", 0))
            listener.listen()
            port = listener.getsockname()[1]
            with socket.create_connection(("127.0.0.1", port)) as client:
                connection, _ = listener.accept()
                connection.close()
                self.assertEqual(client.recv(1), b"")
        with patch.object(
            runner.time, "monotonic", side_effect=[0, 0, 16]
        ), patch.object(runner.time, "sleep"):
            runner._stop_services({}, (port,))

    def test_temporary_cleanup_retries_transient_file_locks(self) -> None:
        with patch.object(
            runner.shutil,
            "rmtree",
            side_effect=[PermissionError("synthetic lock"), None],
        ) as remove, patch.object(runner.time, "sleep"):
            runner._remove_scratch(self.root / "synthetic")
        self.assertEqual(remove.call_count, 2)

    def test_persistent_temporary_file_lock_is_a_cleanup_failure(self) -> None:
        with patch.object(
            runner.shutil,
            "rmtree",
            side_effect=PermissionError("synthetic persistent lock"),
        ), patch.object(
            runner.time, "monotonic", side_effect=[0, 16]
        ), self.assertRaises(
            PermissionError
        ):
            runner._remove_scratch(self.root / "synthetic")

    def test_backend_readiness_failure_cleans_all_started_services(self) -> None:
        for group, real_delete_enabled in (
            ("last-orders", False),
            ("account-deletion", True),
        ):
            with self.subTest(group=group):
                owners = [Mock(), Mock()]
                with ExitStack() as stack:
                    stack.enter_context(patch.object(runner, "_require_free_ports"))
                    stack.enter_context(patch.object(runner, "_remove_stale_hub_locator"))
                    stack.enter_context(
                        patch.object(runner, "_find_firebase", return_value=["firebase"])
                    )
                    stack.enter_context(
                        patch.object(runner, "_tool", side_effect=lambda name: name)
                    )
                    stack.enter_context(patch.object(runner, "_wait_for_emulators"))
                    stack.enter_context(patch.object(runner, "_run_command", return_value=0))
                    process_tree = stack.enter_context(
                        patch.object(runner, "ProcessTree", side_effect=owners)
                    )
                    stack.enter_context(
                        patch.object(
                            runner, "_wait_for_url", side_effect=TimeoutError("synthetic")
                        )
                    )
                    with self.assertRaises(TimeoutError):
                        runner._run_group(
                            group, self.root / "backend", self.root, self.root
                        )
                for owner in owners:
                    owner.stop.assert_called_once()

                backend_call = process_tree.call_args_list[1]
                backend_env = backend_call.kwargs["env"]
                self.assertEqual(
                    backend_env["ENABLE_ADMIN_DELETE_REQUESTS"],
                    "true" if real_delete_enabled else "false",
                )
                self.assertEqual(
                    backend_env["ADMIN_DELETE_DRY_RUN"],
                    "false" if real_delete_enabled else "true",
                )
                self.assertEqual(
                    "-enable-real-auth-delete" in backend_call.args[0],
                    real_delete_enabled,
                )

    def test_stream_forwarders_are_started_checked_and_stopped(self) -> None:
        owners = [Mock(), Mock(), Mock(), Mock()]
        with ExitStack() as stack:
            ports = stack.enter_context(patch.object(runner, "_require_free_ports"))
            stack.enter_context(patch.object(runner, "_remove_stale_hub_locator"))
            stack.enter_context(
                patch.object(runner, "_find_firebase", return_value=["firebase"])
            )
            stack.enter_context(
                patch.object(runner, "_tool", side_effect=lambda name: name)
            )
            stack.enter_context(patch.object(runner, "_wait_for_emulators"))
            stack.enter_context(patch.object(runner, "_run_command", return_value=0))
            stack.enter_context(patch.object(runner, "_verify_backend_startup"))
            processes = stack.enter_context(
                patch.object(runner, "ProcessTree", side_effect=owners)
            )
            readiness = stack.enter_context(patch.object(runner, "_wait_for_url"))
            self.assertEqual(
                runner._run_group("last-orders", self.root / "backend", self.root, self.root),
                0,
            )
        self.assertIn(8083, ports.call_args_list[0].args[0])
        self.assertIn(8084, ports.call_args_list[0].args[0])
        self.assertEqual(
            processes.call_args_list[2].args[0],
            ["node", str(runner.E2E_DIR / "stream-port-proxy.js")],
        )
        checked = [call.args[0] for call in readiness.call_args_list]
        self.assertIn("http://127.0.0.1:8083/healthz", checked)
        self.assertIn("http://127.0.0.1:8084/healthz", checked)
        for owner in owners:
            owner.stop.assert_called_once()

    def test_stream_forwarder_readiness_failure_cleans_started_services(self) -> None:
        owners = [Mock(), Mock(), Mock()]
        with ExitStack() as stack:
            stack.enter_context(patch.object(runner, "_require_free_ports"))
            stack.enter_context(patch.object(runner, "_remove_stale_hub_locator"))
            stack.enter_context(
                patch.object(runner, "_find_firebase", return_value=["firebase"])
            )
            stack.enter_context(
                patch.object(runner, "_tool", side_effect=lambda name: name)
            )
            stack.enter_context(patch.object(runner, "_wait_for_emulators"))
            stack.enter_context(patch.object(runner, "_run_command", return_value=0))
            stack.enter_context(patch.object(runner, "_verify_backend_startup"))
            stack.enter_context(
                patch.object(runner, "ProcessTree", side_effect=owners)
            )
            stack.enter_context(
                patch.object(
                    runner, "_wait_for_url", side_effect=[None, TimeoutError("synthetic")]
                )
            )
            with self.assertRaises(TimeoutError):
                runner._run_group("last-orders", self.root / "backend", self.root, self.root)
        for owner in owners:
            owner.stop.assert_called_once()

    def test_interruption_during_bootstrap_cleans_emulators(self) -> None:
        owner = Mock()
        with ExitStack() as stack:
            stack.enter_context(patch.object(runner, "_require_free_ports"))
            stack.enter_context(patch.object(runner, "_remove_stale_hub_locator"))
            stack.enter_context(
                patch.object(runner, "_find_firebase", return_value=["firebase"])
            )
            stack.enter_context(
                patch.object(runner, "_tool", side_effect=lambda name: name)
            )
            stack.enter_context(patch.object(runner, "_wait_for_emulators"))
            stack.enter_context(
                patch.object(runner, "_run_command", side_effect=KeyboardInterrupt)
            )
            stack.enter_context(patch.object(runner, "ProcessTree", return_value=owner))
            with self.assertRaises(KeyboardInterrupt):
                runner._run_group("frontend", None, self.root, self.root)
        owner.stop.assert_called_once()

    def test_real_owned_child_exit_code_is_propagated(self) -> None:
        self.assertEqual(
            runner._run_command(
                [sys.executable, "-c", "raise SystemExit(7)"],
                self.root,
                runner._environment(),
            ),
            7,
        )

    @unittest.skipUnless(os.name == "nt", "Windows native exit-code regression")
    def test_native_windows_exit_code_does_not_overflow_wrapper(self) -> None:
        self.assertEqual(
            runner._run_command(
                [sys.executable, "-c", "import os; os._exit(-1073741510)"],
                self.root,
                runner._environment(),
            ),
            3221225786,
        )

    def test_posix_cleanup_waits_for_running_descendants_but_not_zombies(self) -> None:
        owner = ProcessTree.__new__(ProcessTree)
        owner.process = Mock(pid=12345, stdin=None)
        owner.job = None
        with patch.object(process_owner.os, "name", "posix"), patch.object(
            process_owner.os, "killpg", create=True
        ) as kill_group, patch.object(
            process_owner.signal, "SIGKILL", 9, create=True
        ), patch.object(
            process_owner.subprocess,
            "run",
            side_effect=[
                subprocess.CompletedProcess([], 0, stdout="R\n"),
                subprocess.CompletedProcess([], 0, stdout="Z\n"),
            ],
        ) as inspect_group, patch.object(process_owner.time, "sleep"):
            owner.stop()
        kill_group.assert_any_call(owner.process.pid, 9)
        self.assertEqual(inspect_group.call_count, 2)

    def test_posix_cleanup_reports_descendant_timeout(self) -> None:
        with patch.object(process_owner.os, "killpg", create=True), patch.object(
            process_owner.time, "monotonic", side_effect=[0, 16]
        ), self.assertRaisesRegex(TimeoutError, "POSIX process tree"):
            process_owner._wait_for_posix_group(12345)

    def test_descendant_does_not_survive_launcher_exit(self) -> None:
        child_code = (
            "import socket; server=socket.socket(); server.bind(('127.0.0.1',0));"
            "server.listen(); print(server.getsockname()[1],flush=True); server.accept()"
        )
        parent_code = (
            "import subprocess,sys; "
            f"child=subprocess.Popen([sys.executable,'-c',{child_code!r}],stdout=subprocess.PIPE,text=True); "
            "print(child.stdout.readline(),end='',flush=True)"
        )
        with (self.root / "port.txt").open("w", encoding="utf-8") as output:
            owner = ProcessTree(
                [sys.executable, "-c", parent_code],
                cwd=self.root,
                env=runner._environment(),
                stdout=output,
            )
            try:
                self.assertEqual(owner.process.wait(timeout=15), 0)
            finally:
                owner.stop()
        port = int((self.root / "port.txt").read_text(encoding="utf-8"))
        runner._require_free_ports((port,))


if __name__ == "__main__":
    unittest.main()
