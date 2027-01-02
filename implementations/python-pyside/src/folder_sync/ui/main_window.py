"""Minimal PySide6 dashboard following the shared functional contract.

All filesystem decisions stay in ``folder_sync.core``.  Workers run scans,
checks and copies off the Qt GUI thread and emit progress through queued Qt
signals; progress events are throttled to at most ~10 Hz while always
delivering terminal states.
"""

from __future__ import annotations

import os
import sys
import time
import sqlite3
from contextlib import closing
import uuid
from collections import Counter
from pathlib import Path

from PySide6.QtCore import QThread, Qt, Signal
from PySide6.QtWidgets import (
    QAbstractItemView,
    QApplication,
    QFileDialog,
    QGridLayout,
    QGroupBox,
    QHBoxLayout,
    QHeaderView,
    QLabel,
    QLineEdit,
    QListWidget,
    QMainWindow,
    QProgressBar,
    QPushButton,
    QSplitter,
    QTableWidget,
    QTableWidgetItem,
    QVBoxLayout,
    QWidget,
)

from ..core.recovery import recover_published
from ..core.appstate import default_db_path, profile_id_for
from ..core.control import RunControl
from ..core.errors import CancelledError, ChangedError
from ..core.executor import Execution, ItemStatus, ProgressEvent, RunSummary, execute
from ..core.lock import LOCK_NAME, acquire_lab_lock
from ..core.model import OperationKind, SyncMode
from ..core.paths import validate_pair
from ..core.preview import Preview, analyze_pair
from ..core.store import Profile, Store
from ..core.volume import volume_for_path

_ACTION_LABELS = {
    OperationKind.COPY_NEW: "copiar nuevo",
    OperationKind.REPLACE: "reemplazar",
    OperationKind.CREATE_DIRECTORY: "crear carpeta",
    OperationKind.UNCHANGED: "sin cambios",
    OperationKind.CONFLICT: "conflicto",
    OperationKind.PENDING_ABSENCE: "ausencia pendiente",
}


def format_bytes(value: int) -> str:
    units = ["B", "KiB", "MiB", "GiB", "TiB"]
    amount = float(value)
    for unit in units:
        if amount < 1024 or unit == units[-1]:
            if unit == "B":
                return f"{int(amount)} {unit}"
            return f"{amount:.1f} {unit}"
        amount /= 1024
    return f"{value} B"


def _format_volume(prefix: str, volume) -> str:
    return (
        f"{prefix}: {volume.filesystem} · total {format_bytes(volume.total_bytes)} · "
        f"libre {format_bytes(volume.free_bytes)} · ocupado {format_bytes(volume.used_bytes)}\n"
        f"ID: {volume.identity}"
    )


class AnalyzeWorker(QThread):
    finished_preview = Signal(object)
    failed = Signal(str)

    def __init__(
        self, left: str, right: str, lock_name: str, parent: QWidget | None = None
    ) -> None:
        super().__init__(parent)
        self.left = left
        self.right = right
        self.lock_name = lock_name
        self.control = RunControl()

    def run(self) -> None:
        try:
            with acquire_lab_lock(name=self.lock_name):
                self.control.checkpoint()
                pair = validate_pair(self.left, self.right)
                preview = analyze_pair(pair, self.control)
                self.finished_preview.emit(preview)
        except CancelledError:
            self.failed.emit("Análisis cancelado")
        except Exception as exc:  # report to UI instead of crashing the thread
            self.failed.emit(str(exc))


class SyncWorker(QThread):
    progress = Signal(object)
    finished_summary = Signal(object)
    failed = Signal(str)

    def __init__(
        self,
        left: str,
        right: str,
        preview: Preview,
        db_path: Path,
        lock_name: str,
        parent: QWidget | None = None,
    ) -> None:
        super().__init__(parent)
        self.left = left
        self.right = right
        self.preview = preview
        self.db_path = Path(db_path)
        self.lock_name = lock_name
        self.control = RunControl()
        self._last_emit = 0.0

    def _emit_throttled(self, event: ProgressEvent) -> None:
        now = time.monotonic()
        terminal = event.phase == "completed" or event.status is ItemStatus.COMPLETED
        at_end = event.bytes_total > 0 and event.bytes_done >= event.bytes_total
        if terminal or at_end or now - self._last_emit >= 0.1:
            self._last_emit = now
            self.progress.emit(event)

    def run(self) -> None:
        try:
            with acquire_lab_lock(name=self.lock_name):
                self.control.checkpoint()
                pair = validate_pair(self.left, self.right)
                fresh = analyze_pair(pair, self.control)
                if fresh.plan.has_conflicts:
                    raise ChangedError("Resuelve los conflictos antes de sincronizar")
                if fresh.plan.issues:
                    details = "; ".join(
                        (
                            f"{issue.relative_path}: {issue.reason}"
                            if issue.relative_path
                            else issue.reason
                        )
                        for issue in fresh.plan.issues[:5]
                    )
                    raise ChangedError(
                        f"El análisis contiene {len(fresh.plan.issues)} incidencia(s); "
                        f"no se copió nada ({details})"
                    )
                if fresh.plan != self.preview.plan:
                    raise ChangedError(
                        "Las carpetas cambiaron después del análisis; analiza de nuevo"
                    )
                left_volume = volume_for_path(pair.left.path)
                right_volume = volume_for_path(pair.right.path)
                self.db_path.parent.mkdir(parents=True, exist_ok=True)
                with Store.open(self.db_path) as store:
                    profile_id = profile_id_for(pair)
                    profile = Profile(
                        id=profile_id,
                        left_path=pair.left.path,
                        right_path=pair.right.path,
                        left_volume=left_volume.identity,
                        right_volume=right_volume.identity,
                        mode=SyncMode.ONE_WAY,
                    )
                    existing = store.load_profile(profile_id)
                    if existing is None:
                        store.save_profile(profile)
                    elif (
                        existing.left_path != profile.left_path
                        or existing.right_path != profile.right_path
                        or existing.left_volume != profile.left_volume
                        or existing.right_volume != profile.right_volume
                    ):
                        raise ChangedError(
                            "La identidad de volumen o ruta difiere del perfil guardado; revisa el perfil"
                        )
                    if recover_published(store, profile, self.control):
                        raise ChangedError("Temporal recuperado en .folder-sync-lab/recovery. Vuelve a analizar.")
                    run_id = uuid.uuid4().hex
                    store.begin_run(run_id, profile_id)
                    summary = execute(
                        Execution(
                            plan=fresh.plan,
                            store=store,
                            run_id=run_id,
                            profile_id=profile_id,
                            left=pair.left.path,
                            right=pair.right.path,
                            control=self.control,
                        ),
                        self._emit_throttled,
                    )
                self.finished_summary.emit(summary)
        except CancelledError:
            self.failed.emit("Operación cancelada")
        except Exception as exc:
            self.failed.emit(str(exc))


class MainWindow(QMainWindow):
    def __init__(
        self,
        db_path: Path | str | None = None,
        lock_name: str | None = None,
        parent: QWidget | None = None,
    ) -> None:
        super().__init__(parent)
        self.setWindowTitle("Folder Sync Lab — Python")
        self.resize(1100, 720)
        self._db_path = Path(db_path) if db_path is not None else default_db_path()
        self._lock_name = (
            lock_name
            or os.environ.get("FOLDER_SYNC_LAB_TEST_LOCK_NAME")
            or LOCK_NAME
        )
        self._worker: QThread | None = None
        self._preview: Preview | None = None
        self._syncing = False
        self._rows: dict[str, int] = {}
        self._files_total = 0
        self._files_done = 0
        self._bytes_total = 0
        self._bytes_completed = 0
        self._build_ui()
        self._history_path = self._db_path.with_name(self._db_path.name + '.history.sqlite')
        self._history_event()

    def _history_event(self, message: str | None = None) -> None:
        if message is not None:
            message = (f"{time.strftime('%Y-%m-%d')} {message} · "
                       f"{self.left_edit.text()} → {self.right_edit.text()}")
            self.history.addItem(message)
        elif not self._history_path.exists():
            return
        try:
            self._history_path.parent.mkdir(parents=True, exist_ok=True)
            with closing(sqlite3.connect(self._history_path, timeout=0.3)) as db:
                db.execute('CREATE TABLE IF NOT EXISTS events(id INTEGER PRIMARY KEY, message TEXT NOT NULL)')
                if message is None:
                    rows = db.execute('SELECT message FROM events ORDER BY id DESC LIMIT 500').fetchall()
                    for row in reversed(rows):
                        self.history.addItem(row[0])
                else:
                    db.execute('INSERT INTO events(message) VALUES (?)', (message,))
                    db.commit()
        except (OSError, sqlite3.Error) as exc:
            self.history.addItem(f'Historial local no disponible: {exc}')

    # ------------------------------------------------------------------ UI
    def _build_ui(self) -> None:
        central = QWidget(self)
        self.setCentralWidget(central)
        layout = QVBoxLayout(central)

        folders = QGroupBox("Carpetas (A → B, unidireccional)", central)
        grid = QGridLayout(folders)
        self.left_edit = QLineEdit(folders)
        self.right_edit = QLineEdit(folders)
        self.left_edit.setPlaceholderText("Carpeta de origen (A)")
        self.right_edit.setPlaceholderText("Carpeta de destino (B)")
        self.left_browse = QPushButton("Examinar…", folders)
        self.right_browse = QPushButton("Examinar…", folders)
        grid.addWidget(QLabel("Origen (A):", folders), 0, 0)
        grid.addWidget(self.left_edit, 0, 1)
        grid.addWidget(self.left_browse, 0, 2)
        grid.addWidget(QLabel("Destino (B):", folders), 1, 0)
        grid.addWidget(self.right_edit, 1, 1)
        grid.addWidget(self.right_browse, 1, 2)
        grid.addWidget(
            QLabel(
                "Dirección: A → B · unidireccional · sin propagación de borrados",
                folders,
            ),
            2,
            0,
            1,
            3,
        )
        layout.addWidget(folders)

        volumes = QGroupBox("Unidades", central)
        volume_layout = QHBoxLayout(volumes)
        self.left_volume_label = QLabel("A: —", volumes)
        self.right_volume_label = QLabel("B: —", volumes)
        self.left_volume_label.setWordWrap(True)
        self.right_volume_label.setWordWrap(True)
        volume_layout.addWidget(self.left_volume_label, 1)
        volume_layout.addWidget(self.right_volume_label, 1)
        layout.addWidget(volumes)

        summary_box = QGroupBox("Resumen del análisis", central)
        summary_grid = QGridLayout(summary_box)
        self.new_label = QLabel("0", summary_box)
        self.replaced_label = QLabel("0", summary_box)
        self.unchanged_label = QLabel("0", summary_box)
        self.conflict_label = QLabel("0", summary_box)
        self.issue_label = QLabel("0", summary_box)
        self.bytes_label = QLabel("0", summary_box)
        for column, (caption, widget) in enumerate(
            [
                ("Nuevos", self.new_label),
                ("Reemplazos", self.replaced_label),
                ("Iguales", self.unchanged_label),
                ("Conflictos", self.conflict_label),
                ("Incidencias", self.issue_label),
                ("Bytes previstos", self.bytes_label),
            ]
        ):
            summary_grid.addWidget(QLabel(caption, summary_box), 0, column)
            summary_grid.addWidget(widget, 1, column)
        layout.addWidget(summary_box)

        progress_box = QGroupBox("Progreso", central)
        progress_layout = QVBoxLayout(progress_box)
        row = QHBoxLayout()
        self.progress = QProgressBar(progress_box)
        self.progress.setRange(0, 1)
        self.progress.setValue(0)
        self.progress.setFormat("Sin análisis")
        self.progress.setEnabled(False)
        self.files_label = QLabel("Archivos: 0/0", progress_box)
        row.addWidget(self.progress, 1)
        row.addWidget(self.files_label)
        progress_layout.addLayout(row)
        self.status_label = QLabel("Inactivo", progress_box)
        self.status_label.setWordWrap(True)
        progress_layout.addWidget(self.status_label)
        layout.addWidget(progress_box)

        splitter = QSplitter(Qt.Orientation.Horizontal, central)
        self.table = QTableWidget(0, 6, splitter)
        self.table.setHorizontalHeaderLabels(
            ["Ruta", "Acción", "Dirección", "Tamaño", "Estado", "Detalle"]
        )
        self.table.setEditTriggers(QAbstractItemView.EditTrigger.NoEditTriggers)
        self.table.setSelectionBehavior(QAbstractItemView.SelectionBehavior.SelectRows)
        self.table.horizontalHeader().setSectionResizeMode(
            0, QHeaderView.ResizeMode.Stretch
        )
        self.table.verticalHeader().setVisible(False)
        history_panel = QWidget(splitter)
        history_layout = QVBoxLayout(history_panel)
        history_layout.addWidget(QLabel("Historial de ejecuciones", history_panel))
        self.history = QListWidget(history_panel)
        history_layout.addWidget(self.history)
        self.restore_button = QPushButton('Restaurar versión como copia…', history_panel)
        self.restore_button.clicked.connect(self._restore_version)
        history_layout.addWidget(self.restore_button)
        splitter.addWidget(self.table)
        splitter.addWidget(history_panel)
        splitter.setStretchFactor(0, 3)
        splitter.setStretchFactor(1, 1)
        layout.addWidget(splitter, 1)

        buttons = QHBoxLayout()
        self.analyze_button = QPushButton("Analizar", central)
        self.sync_button = QPushButton("Sincronizar", central)
        self.pause_button = QPushButton("Pausar", central)
        self.cancel_button = QPushButton("Cancelar", central)
        self.sync_button.setEnabled(False)
        self.pause_button.setEnabled(False)
        self.cancel_button.setEnabled(False)
        buttons.addStretch(1)
        for button in (
            self.analyze_button,
            self.sync_button,
            self.pause_button,
            self.cancel_button,
        ):
            buttons.addWidget(button)
        layout.addLayout(buttons)

        self.analyze_button.clicked.connect(self._on_analyze)
        self.sync_button.clicked.connect(self._on_sync)
        self.pause_button.clicked.connect(self._on_pause)
        self.cancel_button.clicked.connect(self._on_cancel)
        self.left_browse.clicked.connect(lambda: self._browse(self.left_edit))
        self.right_browse.clicked.connect(lambda: self._browse(self.right_edit))
        self.left_edit.textChanged.connect(self._on_paths_changed)
        self.right_edit.textChanged.connect(self._on_paths_changed)

    def set_folders(self, left: str, right: str) -> None:
        self.left_edit.setText(left)
        self.right_edit.setText(right)

    def _restore_version(self) -> None:
        from ..core.backup import restore_copy
        from ..core.errors import SyncError

        root = Path(self.right_edit.text().strip())
        versions = root / '.folder-sync-lab' / 'versions'
        if not root.is_absolute() or not versions.is_dir():
            self.status_label.setText('Selecciona un destino con versiones guardadas')
            return
        version, _ = QFileDialog.getOpenFileName(self, 'Selecciona una versión', str(versions), 'Versiones (*.bak)')
        if not version:
            return
        output, _ = QFileDialog.getSaveFileName(self, 'Guardar con un nombre nuevo')
        if not output:
            return
        try:
            with acquire_lab_lock(name=self._lock_name):
                restore_copy(root, Path(version), Path(output))
        except (OSError, SyncError) as exc:
            self.status_label.setText(f'No se pudo restaurar: {exc}')
            return
        self._on_paths_changed()
        self.status_label.setText(f'Copia restaurada: {output}')
        self._history_event(f"{time.strftime('%H:%M:%S')} · Restaurado: {output}")

    def _browse(self, target: QLineEdit) -> None:
        directory = QFileDialog.getExistingDirectory(self, "Seleccionar carpeta")
        if directory:
            target.setText(directory)

    def _is_busy(self) -> bool:
        return self._worker is not None

    def _update_buttons(self) -> None:
        busy = self._is_busy()
        for widget in (
            self.left_edit,
            self.right_edit,
            self.left_browse,
            self.right_browse,
            self.analyze_button,
        ):
            widget.setEnabled(not busy)
        has_valid_preview = (
            self._preview is not None and not self._preview.plan.issues
            and not self._preview.plan.has_conflicts
        )
        self.restore_button.setEnabled(not busy)
        self.sync_button.setEnabled(not busy and has_valid_preview)
        self.pause_button.setEnabled(busy and self._syncing)
        self.cancel_button.setEnabled(busy)

    def _release_worker(self) -> None:
        worker = self._worker
        self._worker = None
        if worker is not None:
            worker.wait(5000)
            worker.deleteLater()

    def _on_paths_changed(self, *_args: object) -> None:
        if self._is_busy() or self._preview is None:
            return
        self._preview = None
        self._clear_table()
        self._reset_summary()
        self.progress.setRange(0, 1)
        self.progress.setValue(0)
        self.progress.setFormat("Sin análisis")
        self.progress.setEnabled(False)
        self.files_label.setText("Archivos: 0/0")
        self.status_label.setText("Carpetas modificadas; analiza de nuevo")
        self._update_buttons()

    def _clear_table(self) -> None:
        self._rows.clear()
        self.table.setRowCount(0)

    def _reset_summary(self) -> None:
        for label in (
            self.new_label,
            self.replaced_label,
            self.unchanged_label,
            self.conflict_label,
            self.issue_label,
            self.bytes_label,
        ):
            label.setText("0")

    def _add_row(
        self,
        relative_path: str,
        action: str,
        direction: str,
        size: str,
        status: str,
        detail: str,
    ) -> int:
        row = self.table.rowCount()
        self.table.insertRow(row)
        for column, text in enumerate(
            (relative_path, action, direction, size, status, detail)
        ):
            self.table.setItem(row, column, QTableWidgetItem(text))
        return row

    # ------------------------------------------------------------- analysis
    def _on_analyze(self) -> None:
        if self._is_busy():
            return
        left = self.left_edit.text().strip()
        right = self.right_edit.text().strip()
        if not left or not right:
            self.status_label.setText("Error: selecciona ambas carpetas")
            return
        self._preview = None
        self._clear_table()
        self._reset_summary()
        self.left_volume_label.setText("A: —")
        self.right_volume_label.setText("B: —")
        self.progress.setRange(0, 0)
        self.progress.setFormat("Analizando…")
        self.progress.setEnabled(True)
        self.files_label.setText("Archivos: 0/0")
        self.status_label.setText(
            "Analizando ambas carpetas (solo lectura, sin inventar porcentaje)…"
        )
        worker = AnalyzeWorker(left, right, self._lock_name, self)
        worker.finished_preview.connect(self._on_preview_ready)
        worker.failed.connect(self._on_failed)
        self._worker = worker
        self._syncing = False
        self._update_buttons()
        worker.start()

    def _on_preview_ready(self, preview: Preview) -> None:
        self._release_worker()
        self._preview = preview
        self._syncing = False
        self.left_volume_label.setText(
            _format_volume("A", preview.left_volume)
        )
        self.right_volume_label.setText(
            _format_volume("B", preview.right_volume)
        )
        plan = preview.plan
        counts = Counter(operation.kind for operation in plan.operations)
        self.new_label.setText(str(counts[OperationKind.COPY_NEW]))
        self.replaced_label.setText(str(counts[OperationKind.REPLACE]))
        self.unchanged_label.setText(str(counts[OperationKind.UNCHANGED]))
        self.conflict_label.setText(
            str(
                counts[OperationKind.CONFLICT]
                + counts[OperationKind.PENDING_ABSENCE]
            )
        )
        self.issue_label.setText(str(len(plan.issues)))
        self.bytes_label.setText(str(plan.transfer_bytes))

        self._clear_table()
        for operation in plan.operations:
            if operation.kind == OperationKind.UNCHANGED:
                status = "sin cambios"
            elif operation.kind in (
                OperationKind.CONFLICT,
                OperationKind.PENDING_ABSENCE,
            ):
                status = "requiere decisión"
            else:
                status = "pendiente"
            direction = (
                "A → B"
                if operation.direction is not None
                else "—"
            )
            detail = ""
            if operation.kind == OperationKind.CONFLICT:
                detail = "Requiere decisión manual"
            elif operation.kind == OperationKind.PENDING_ABSENCE:
                detail = "Sin propagar borrado"
            row = self._add_row(
                operation.relative_path,
                _ACTION_LABELS[operation.kind],
                direction,
                str(operation.bytes),
                status,
                detail,
            )
            self._rows[operation.relative_path] = row
        for issue in plan.issues:
            self._add_row(
                issue.relative_path or "<raíz>",
                "incidencia",
                "—",
                "0",
                "bloqueado",
                issue.reason,
            )

        self._bytes_total = plan.transfer_bytes
        self._bytes_completed = 0
        self._files_total = sum(
            1
            for operation in plan.operations
            if operation.kind
            in (
                OperationKind.COPY_NEW,
                OperationKind.REPLACE,
                OperationKind.CREATE_DIRECTORY,
            )
        )
        self._files_done = 0
        self.files_label.setText(f"Archivos: 0/{self._files_total}")
        if plan.transfer_bytes > 0:
            self.progress.setRange(0, 10000)
            self.progress.setValue(0)
            self.progress.setFormat("%p%")
            self.progress.setEnabled(True)
        else:
            self.progress.setRange(0, 1)
            self.progress.setValue(0)
            self.progress.setFormat("Sin bytes transferibles")
            self.progress.setEnabled(False)
        if plan.has_conflicts:
            self.status_label.setText("Resuelve los conflictos de archivo y carpeta y vuelve a analizar")
        elif plan.issues:
            self.status_label.setText(
                f"Análisis con {len(plan.issues)} incidencia(s): "
                "sincronización bloqueada; no se escribirá nada"
            )
        else:
            self.status_label.setText(
                "Listo para confirmar: revisa las operaciones antes de sincronizar"
            )
        self._update_buttons()

    # ------------------------------------------------------------------ sync
    def _on_sync(self) -> None:
        if self._is_busy() or self._preview is None:
            return
        if self._preview.plan.has_conflicts:
            return
        if self._preview.plan.issues:
            return
        left = self.left_edit.text().strip()
        right = self.right_edit.text().strip()
        preview = self._preview
        for operation in preview.plan.operations:
            row = self._rows.get(operation.relative_path)
            if row is None:
                continue
            if operation.kind in (
                OperationKind.COPY_NEW,
                OperationKind.REPLACE,
                OperationKind.CREATE_DIRECTORY,
            ):
                self.table.item(row, 4).setText("pendiente")
                self.table.item(row, 5).setText("")
        self._syncing = True
        self._bytes_total = preview.plan.transfer_bytes
        self._bytes_completed = 0
        self._files_total = sum(
            1
            for operation in preview.plan.operations
            if operation.kind
            in (
                OperationKind.COPY_NEW,
                OperationKind.REPLACE,
                OperationKind.CREATE_DIRECTORY,
            )
        )
        self._files_done = 0
        self.files_label.setText(f"Archivos: 0/{self._files_total}")
        if self._bytes_total > 0:
            self.progress.setRange(0, 10000)
            self.progress.setValue(0)
            self.progress.setFormat("%p%")
            self.progress.setEnabled(True)
        else:
            self.progress.setRange(0, 1)
            self.progress.setValue(0)
            self.progress.setFormat("Sin bytes transferibles")
            self.progress.setEnabled(False)
        self.pause_button.setText("Pausar")
        self.status_label.setText("Ejecutando…")
        worker = SyncWorker(
            left, right, preview, self._db_path, self._lock_name, self
        )
        worker.progress.connect(self._on_progress)
        worker.finished_summary.connect(self._on_summary)
        worker.failed.connect(self._on_failed)
        self._worker = worker
        self._update_buttons()
        worker.start()

    def _on_progress(self, event: ProgressEvent) -> None:
        row = self._rows.get(event.relative_path)
        if row is not None:
            if event.phase == "copying":
                status, detail = "copiando", f"{event.bytes_done} / {event.bytes_total} B"
            elif event.phase == "verifying":
                status, detail = "verificando", f"{event.bytes_done} / {event.bytes_total} B"
            elif event.phase == "completed":
                status, detail = "completado", ""
            else:
                status, detail = event.phase, ""
            self.table.item(row, 4).setText(status)
            self.table.item(row, 5).setText(detail)
        if event.phase == "completed":
            self._bytes_completed += event.bytes_total
            self._files_done += 1
            if self._bytes_total > 0:
                self.progress.setValue(min(9999, self._bytes_completed * 10000 // self._bytes_total))
            self.files_label.setText(
                f"Archivos: {self._files_done}/{self._files_total}"
            )
            self.status_label.setText(f"Completado: {event.relative_path}")
        elif event.phase in ("copying", "verifying"):
            # Progress by bytes is counted from the preview total; verification
            # is shown separately and never as extra copied bytes.
            done = self._bytes_completed + (
                event.bytes_done
                if event.phase == "copying"
                else event.bytes_total
            )
            if self._bytes_total > 0:
                self.progress.setValue(min(9999, done * 10000 // self._bytes_total))
            label = "Copiando" if event.phase == "copying" else "Verificando"
            self.status_label.setText(f"{label}: {event.relative_path}")

    def _on_summary(self, summary: RunSummary) -> None:
        self._release_worker()
        self._syncing = False
        for item in summary.failed:
            row = self._rows.get(item.relative_path)
            if row is not None:
                self.table.item(row, 4).setText("error")
                self.table.item(row, 5).setText(item.error or "")
        if summary.cancelled:
            for relative, row in self._rows.items():
                if self.table.item(row, 4).text() == "pendiente":
                    self.table.item(row, 4).setText("cancelado")
                    self.table.item(row, 5).setText("Cancelación cooperativa")
        self._preview = None  # plan is stale after any execution
        if summary.failed:
            outcome = "Completado con incidencias"
        elif summary.cancelled:
            outcome = "Cancelado"
        else:
            outcome = "Completado"
        if not summary.failed and not summary.cancelled and self._bytes_total > 0:
            self.progress.setValue(10000)
        self.files_label.setText(
            f"Archivos: {self._files_done}/{self._files_total}"
        )
        message = (
            f"{outcome}: {len(summary.completed)} completados, "
            f"{len(summary.failed)} fallidos, {len(summary.skipped)} omitidos, "
            f"{summary.copied_bytes} bytes copiados"
        )
        self.status_label.setText(message)
        history_line = (
            f"{time.strftime('%H:%M:%S')} · {outcome} · "
            f"OK {len(summary.completed)} · error {len(summary.failed)} · "
            f"omitidos {len(summary.skipped)} · {summary.copied_bytes} B"
        )
        if summary.failed and summary.failed[0].error:
            history_line += f" · {summary.failed[0].error}"
        self._history_event(history_line)
        self.pause_button.setText("Pausar")
        self._update_buttons()

    def _on_failed(self, message: str) -> None:
        was_syncing = self._syncing
        self._release_worker()
        self._syncing = False
        self._preview = None
        for row in self._rows.values():
            if self.table.item(row, 4).text() in ("pendiente", "copiando", "verificando"):
                self.table.item(row, 4).setText("error")
                self.table.item(row, 5).setText(message)
        self.status_label.setText(f"Error: {message}")
        if was_syncing:
            self._history_event(f"{time.strftime('%H:%M:%S')} · Error · {message}")
        self.pause_button.setText("Pausar")
        self._update_buttons()

    def _on_pause(self) -> None:
        worker = self._worker
        if not isinstance(worker, SyncWorker):
            return
        if worker.control.is_paused:
            worker.control.resume()
            self.pause_button.setText("Pausar")
            self.status_label.setText("Ejecutando…")
        else:
            worker.control.pause()
            self.pause_button.setText("Reanudar")
            self.status_label.setText(
                "Pausado entre bloques: los temporales incompletos no se publican"
            )

    def _on_cancel(self) -> None:
        worker = self._worker
        if worker is not None:
            worker.control.cancel()
            self.status_label.setText("Cancelando…")

    def closeEvent(self, event) -> None:  # noqa: N802 - Qt API name
        worker = self._worker
        if worker is not None:
            worker.control.cancel()
            if not worker.wait(5000):
                event.ignore()
                self.status_label.setText("Cancelando… Espera a que termine antes de cerrar.")
                return
            worker.deleteLater()
            self._worker = None
        super().closeEvent(event)


def main() -> int:
    try:
        app = QApplication.instance() or QApplication(sys.argv)
    except Exception as exc:  # pragma: no cover - depends on Qt platform plugins
        print(f"error: cannot start Qt application: {exc}", file=sys.stderr)
        return 1
    window = MainWindow()
    window.show()
    return int(app.exec())
