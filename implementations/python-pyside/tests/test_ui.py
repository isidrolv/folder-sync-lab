from __future__ import annotations

import os
import time
from pathlib import Path

import pytest

os.environ.setdefault("QT_QPA_PLATFORM", "offscreen")
pytest.importorskip("PySide6")

from PySide6.QtWidgets import QApplication  # noqa: E402

from folder_sync.ui.main_window import MainWindow  # noqa: E402

pytestmark = pytest.mark.skipif(
    os.name != "nt", reason="Windows-only UI smoke test"
)


@pytest.fixture(scope="module")
def qapp():
    app = QApplication.instance() or QApplication([])
    yield app


def wait_until(app: QApplication, predicate, timeout: float = 20.0) -> bool:
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        app.processEvents()
        if predicate():
            return True
        time.sleep(0.01)
    app.processEvents()
    return bool(predicate())


def test_ui_analyze_then_sync_smoke(qapp, tmp_path: Path) -> None:
    left = tmp_path / "left"
    right = tmp_path / "right"
    left.mkdir()
    right.mkdir()
    (left / "hola.txt").write_bytes(b"hola")
    (left / "empty").mkdir()
    (right / "solo.txt").write_bytes(b"conservar")
    lock_name = (
        rf"Global\FolderSyncLab.Execution.v1.Test.ui.{os.getpid()}."
        f"{time.time_ns()}"
    )
    window = MainWindow(db_path=tmp_path / "state.db", lock_name=lock_name)
    try:
        window.set_folders(str(left), str(right))
        window.analyze_button.click()
        assert wait_until(
            qapp, lambda: window._worker is None and window._preview is not None
        ), window.status_label.text()
        assert window.new_label.text() == "1"
        assert window.replaced_label.text() == "0"
        assert window.unchanged_label.text() == "1"
        assert window.conflict_label.text() == "0"
        assert window.issue_label.text() == "0"
        assert window.bytes_label.text() == "4"
        assert window.table.rowCount() == 3
        assert window.sync_button.isEnabled()
        assert not window.pause_button.isEnabled()

        window.sync_button.click()
        assert wait_until(
            qapp, lambda: window._worker is None and window.history.count() == 1
        ), window.status_label.text()
        assert (right / "hola.txt").read_bytes() == b"hola"
        assert (right / "solo.txt").read_bytes() == b"conservar"
        assert (right / "empty").is_dir()
        assert "Completado" in window.status_label.text()
        history_item = window.history.item(0).text()
        assert "Completado" in history_item
        assert "4 B" in history_item
        reopened = MainWindow(db_path=tmp_path / "state.db", lock_name=lock_name)
        assert reopened.history.item(0).text() == history_item
        assert str(right) in history_item
        reopened.close()
        assert not window.sync_button.isEnabled()

        window.analyze_button.click()
        assert wait_until(
            qapp, lambda: window._worker is None and window._preview is not None
        ), window.status_label.text()
        assert window.new_label.text() == "0"
        assert window.replaced_label.text() == "0"
        assert window.unchanged_label.text() == "3"
        assert window.conflict_label.text() == "0"
        assert window.issue_label.text() == "0"
        assert window.bytes_label.text() == "0"
        assert "Sin bytes transferibles" in window.progress.format()
    finally:
        window.close()


def test_ui_blocks_sync_when_analysis_has_issues(qapp, tmp_path: Path) -> None:
    left = tmp_path / "left"
    right = tmp_path / "right"
    left.mkdir()
    right.mkdir()
    (left / "a.txt").write_bytes(b"hola")
    internal = right / ".folder-sync-lab"
    internal.mkdir()
    (internal / "user.txt").write_bytes(b"keep")
    lock_name = (
        rf"Global\FolderSyncLab.Execution.v1.Test.ui.{os.getpid()}."
        f"{time.time_ns()}"
    )
    window = MainWindow(db_path=tmp_path / "state.db", lock_name=lock_name)
    try:
        window.set_folders(str(left), str(right))
        window.analyze_button.click()
        assert wait_until(
            qapp, lambda: window._worker is None and window._preview is not None
        ), window.status_label.text()
        assert window.issue_label.text() == "1"
        assert not window.sync_button.isEnabled()
        assert "bloqueada" in window.status_label.text()
        assert window.table.rowCount() >= 1
        assert not (right / "a.txt").exists()
        assert (internal / "user.txt").read_bytes() == b"keep"
    finally:
        window.close()
