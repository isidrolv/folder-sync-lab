# Python + PySide6 — Plan de implementación del port

**Tarea del plan maestro:** 11 — Python.
**Estado:** **PARCIAL VERIFICADO (2026-12-31).** Motor unidireccional, CLI, persistencia SQLite, journal durable, bloqueo Win32, pruebas pytest y dashboard PySide6 mínimo implementados y ejecutados con evidencia. **No** es paridad completa: faltan bidireccional (bloqueado explícitamente), reconciliación automática de recuperación tras caída, empaquetado PyInstaller, pruebas físicas exFAT/desconexión y prueba manual de la ventana en pantalla real. Ver matriz de aceptación y `implementations/python-pyside/README.md`.

**Objetivo:** aplicación Windows autónoma funcionalmente equivalente a la referencia Rust en el alcance unidireccional, sin invocar su motor ni compartir código, cumpliendo el diseño `../specs/2026-11-16-folder-sync-design.md`.

**Stack:** Python 3.15.2 (mínimo declarado `>=3.11`), solo biblioteca estándar para motor/CLI (`sqlite3`, `hashlib`, `ctypes`, `shutil`, `threading`), PySide6 6.12.0 opcional para la UI, pytest 9.2.0 + jsonschema 4.26.0 para pruebas.

## Dependencias y entorno comprobado

| Componente | Versión / estado comprobado (2026-12-31) |
| --- | --- |
| Python | 3.15.2 en `C:\Users\isidr\AppData\Local\Python\pythoncore-3.15-64\python.exe` |
| pytest | 9.2.0 (global y `.venv` local) |
| jsonschema | 4.26.0 (global y `.venv` local) |
| PySide6 | 6.12.0 instalado **solo** en `implementations/python-pyside/.venv` (con shiboken6 6.12.0, PySide6_Essentials/Addons 6.12.0, PySide6_WebEngine/Pdf 6.12.0.140); ausente en Python global |
| PyInstaller | Ausente / no instalado; empaquetado no verificado |
| SQLite | `sqlite3` de stdlib (compilado con Python 3.15.2) |
| Win32 | `ctypes` contra `kernel32` (CreateFileW, GetVolumePathNameW, GetVolumeNameForVolumeMountPointW, GetVolumeInformationW, CreateMutexW, WaitForSingleObject, ReleaseMutex) |

No se instaló software global ni se cambió configuración global. `.venv` local está ignorado por `.gitignore`.

## Comandos

```powershell
cd implementations/python-pyside
$env:PYTHONPATH = "src"

# Suite con Python global (tests de UI omitidos por falta de PySide6)
python -m pytest

# Suite completa con UI en el .venv local
.\.venv\Scripts\python.exe -m pytest
$env:QT_QPA_PLATFORM = "offscreen"
.\.venv\Scripts\python.exe -m pytest tests/test_ui.py -v

# CLI
python -m folder_sync --version
python -m folder_sync --help
python -m folder_sync analyze <left> <right>
python -m folder_sync analyze <left> <right> --json
python -m folder_sync sync <left> <right>

# UI PySide6 (requiere el .venv con PySide6)
.\.venv\Scripts\python.exe -m folder_sync.ui
```

Resultados registrados:

- `python -m pytest` (global): **95 passed, 2 skipped** (módulo `tests/test_ui.py` omitido por PySide6 ausente; 1 test de mutex compartido omitido porque un proceso externo `folder-sync-lab.exe` de la referencia Rust mantenía `Global\FolderSyncLab.Execution.v1` durante la corrida).
- `.venv\Scripts\python.exe -m pytest` (con PySide6, `QT_QPA_PLATFORM=offscreen`): **98 passed, 0 skipped** en la corrida final, una vez cerrada la instancia Rust que ocupaba el mutex global (corrida previa con la app abierta: 97 passed, 1 skipped por el mismo test de mutex compartido).
- Smoke real de CLI con carpetas temporales (mutex aislado de pruebas): análisis JSON, sincronización, hashes SHA-256 iguales, solo-destino conservado, versión anterior retenida, directorio vacío y archivo de cero bytes creados, segunda ejecución sin cambios (`copied_bytes=0`). Con el nombre de mutex compartido por defecto el análisis devolvió `error: Another synchronization is active` mientras el proceso Rust externo mantenía el mutex.

## Estructura y arquitectura

```text
implementations/python-pyside/
├── pyproject.toml                    metadatos, extras ui/test, scripts, pytest
├── README.md                         estado real, comandos, decisiones y límites
├── .gitignore
├── src/folder_sync/
│   ├── __init__.py, __main__.py, cli.py
│   ├── core/
│   │   ├── model.py                  Entry, Issue, Snapshot, Baseline, Operation, SyncPlan, enums
│   │   ├── planner.py                plan(), valid_path(), valid_temporary_for()
│   │   ├── errors.py                 SyncError y subclases
│   │   ├── control.py                RunControl (pausa/cancelación cooperativa)
│   │   ├── scanner.py                escaneo Windows, SHA-256 streaming, incidencias
│   │   ├── paths.py                  validate_pair(), reparse points, anidamiento
│   │   ├── volume.py                 VolumeInfo (identidad Win32 + shutil.disk_usage)
│   │   ├── fsmeta.py                 atributos Windows, timestamps, apertura sin reparse
│   │   ├── store.py                  Store, Profile, VerifiedEntry (SQLite)
│   │   ├── journal.py                JournalStage, JournalIntent
│   │   ├── stream.py                 copy_to_unpublished(), hash_regular_file()
│   │   ├── backup.py                 Versions (.folder-sync-lab/versions + owner.json)
│   │   ├── executor.py               Execution, execute(), RunSummary, ProgressEvent
│   │   ├── lock.py                   LabGuard, acquire_lab_lock(), mutex común
│   │   ├── preview.py                analyze_folders(), analyze_pair()
│   │   ├── appstate.py               base en %LOCALAPPDATA% e id de perfil
│   │   └── __init__.py
│   ├── windows/
│   │   ├── native.py                 bindings ctypes Win32
│   │   └── __init__.py
│   └── ui/
│       ├── __init__.py, __main__.py, main_window.py
└── tests/
    ├── conftest.py, _lock_child.py
    ├── test_planner.py (22 pruebas)
    ├── test_scenarios.py (5)
    ├── test_scanner.py (15)
    ├── test_store.py (12)
    ├── test_journal.py (11)
    ├── test_executor.py (20)
    ├── test_lock.py (4)
    ├── test_cli.py (8)
    └── test_ui.py (2, solo con PySide6)
```

Separación: `core` no importa Qt ni Rust; `windows/native.py` concentra las llamadas Win32 por ctypes; la UI solo presenta y traduce acciones a workers `QThread`; ninguna decisión de sobrescritura vive en la UI. El motor no usa subprocess ni invoca binarios Rust.

Interfaces idiomáticas:

- `plan(left: Snapshot, right: Snapshot, baseline: Baseline | None, mode: SyncMode) -> SyncPlan`
- `parse` estricto en `Entry/Issue/Snapshot/Baseline/Operation/SyncPlan.from_dict()` y `to_dict()` (metadatos internos de análisis excluidos de JSON)
- `validate_pair(left, right) -> ValidatedPair`; `ValidatedRoot.verify_identity(expected)`
- `scan(root: ValidatedRoot, control: RunControl) -> Snapshot`
- `Store.open(path)`, `save_profile`, `load_profile`, `begin_run`, `load_baseline`, `commit_verified`, `record_intent`, `advance_intent`, `abort_intent`, `pending_intents`, `finalize_intent`
- `execute(execution: Execution, emit=None) -> RunSummary`
- `acquire_lab_lock(timeout=0.0, *, name=LOCK_NAME) -> LabGuard`
- `analyze_folders(left, right, control=None) -> Preview`
- `MainWindow(db_path=None, lock_name=None)` en `folder_sync.ui.main_window`

## Tareas RED/GREEN

Nota de honestidad: en esta ejecución el motor se escribió antes que la suite completa; la primera corrida completa obtuvo 80 aprobadas y 13 fallos, todos de arnés/expectativas (stdin inválido del entorno al lanzar subprocesos, expectativas de conteo de directorios, helper que no aceptaba un `SyncPlan` directo y contención del mutex global por un proceso externo). Tras corregir el arnés y aislar el nombre de mutex en pruebas, no quedaron fallos de comportamiento. Las tareas se marcan según evidencia verificada, no como si se hubiera observado un RED de comportamiento ausente.

- [x] **T11.1 Contrato, proyecto y escenarios:** `pyproject.toml`, pytest configurado con `pythonpath = ["src"]`, parser estricto y pruebas que validan `spec/schemas/scenario-v1.schema.json` con jsonschema, rechazan propiedades desconocidas/timestamps fuera de rango/hashes inválidos y comparan los 3 escenarios activos; los 2 escenarios `two_way` planificados verifican bloqueo explícito con incidencia y cero operaciones.
- [x] **T11.2 Modelo y planificador:** `one_way_retains_destination_only`, `one_way_source_wins`, `same_size_time_different_hash_is_changed`, `identical_content_is_unchanged_despite_timestamp`, `new_file_counts_bytes`, `empty_directory_is_created`, `existing_directory_is_unchanged`, `file_directory_collision_is_conflict`, `unsafe_or_reserved_paths_block_plan`, `case_collision_within_snapshot_blocks_plan`, `windows_case_match_is_not_a_second_file`, `invalid_timestamp_fraction_blocks_plan`, `missing_hash_blocks_plan`, `scanner_issue_blocks_writes`, `two_way_is_explicitly_blocked`, padres conflictivos y `implicit_source/destination`, snapshot inconsistente, overflow de bytes y serialización con solo 4 claves por operación.
- [x] **T11.3 Escáner, rutas y volumen Windows real:** `reject_same_or_nested_root`, `sibling_prefix_is_not_nested`, `reject_junction_alias` (junction real con `mklink /J`), `volume_identity_change_blocks`, `includes_empty_unicode_hidden` (atributo oculto real vía Win32), `inaccessible_is_issue` (archivo abierto con `share_mode=0`), `hash_detects_equal_metadata_change`, `internal_name_collision_is_reported_without_writes`, `owned_internal_area_is_excluded`, `foreign_internal_marker_is_reported`, `nested_junction_is_not_followed`, `internal_name_below_root_is_user_data`, `modified_time_preserves_ntfs_fraction`, `cancelled_scan_stops_without_writes`, hash SHA-256 por streaming de archivo > 1 MiB. Apertura con `CreateFileW(..., FILE_SHARE_READ, FILE_FLAG_OPEN_REPARSE_POINT)` vía ctypes.
- [x] **T11.4 Persistencia SQLite:** `profile_roundtrip`, `new_profile_defaults_one_way`, `schema_version_and_owner_are_recorded`, `failed_entry_never_updates_baseline`, `commit_verified_is_scoped_to_run_profile`, `schema_upgrade_preserves_profile`, `two_stores_do_not_share_mutable_database`, `transaction_failure_rolls_back_all_entries` (trigger SQLite inyectado + reintento posterior), `profile_change_invalidates_old_run_and_baseline`, `future_or_foreign_schema_is_not_adopted`, `unverified_or_unsafe_entry_is_rejected`, `verified_absence_is_saved_without_file_operations`.
- [x] **T11.5 Ejecutor seguro:** `copies_new_file_and_verifies_destination`, `replace_keeps_previous_version`, `destination_only_files_are_never_deleted`, `changed_source_size_keeps_destination_untouched`, `changed_source_same_size_keeps_destination_untouched`, `destination_changes_blocks_replace`, `cancellation_keeps_already_published_files`, `pause_does_not_publish_incomplete_temporary` (pausa real entre bloques en hilo), `second_run_reports_no_changes`, `plan_with_issues_copies_nothing`, `internal_folder_without_marker_blocks_execution` (marker ausente y ajeno), `zero_byte_file_completes_without_division`, `replace_with_zero_bytes_retains_previous`, `creates_empty_directory_and_implicit_parents`, `preserves_modified_time`, `unicode_and_spaces_are_copied_and_right_only_kept`, `large_file_streams_across_blocks`, `injected_failure_mid_copy_cleans_temp_and_keeps_destination`, `injected_failure_before_publish_cleans_temp_and_aborts_intent`, `injected_failure_after_publish_keeps_pending_and_blocks_run`.
- [x] **T11.6 Journal, bloqueo y límites de recuperación:** journal durable probado (`intent_survives_restart_before_any_write`, transiciones ordenadas y durables, un solo intento pendiente por perfil, perfil inmutable con recuperación pendiente, runs obsoletos bloqueados, finalización fallida conserva pendiente y baseline previa, intenciones inválidas/duplicadas rechazadas, `abort_intent` solo antes de publicar). Mutex Win32 con `CreateMutexW`/`WaitForSingleObject`/`ReleaseMutex`: `cross_process_exclusion_release_and_abandoned_state` con proceso hijo real, `waiting_acquire_times_out_and_release_is_thread_owned`. **Recovery/reconciliador automático y limpieza de temporales tras caída: no implementados** (pendiente).
- [x] **T11.7 Dashboard PySide6 (mínimo, headless):** `ui_analyze_then_sync_smoke` (analizar, resumen, tabla, sincronizar en hilo, historial, reanálisis sin cambios, solo-destino conservado) y `ui_blocks_sync_when_analysis_has_issues`, ejecutadas con `QT_QPA_PLATFORM=offscreen` y PySide6 6.12.0. No probado en pantalla real, escalado, teclado ni diálogos nativos.
- [ ] **T11.8 Bidireccional e historial persistente:** no implementado en este port; `two_way` bloqueado explícitamente. La UI mantiene historial solo en memoria de la sesión; SQLite guarda perfiles/runs/baseline/journal, sin historial detallado de resultados.
- [x] **T11.9 CLI y smoke de aceptación unidireccional:** `python -m folder_sync analyze/sync/--json/--help/--version` probado con subprocesos reales (`test_cli.py`) y smoke manual con carpetas temporales (hashes iguales, solo-destino conservado, versión retenida, segunda ejecución sin cambios, bloqueo con carpeta interna ajena y mutex ocupado).
- [ ] **T11.10 Distribución y validación física:** sin PyInstaller instalado no hay empaquetado/ ejecutable de distribución verificado; sin volumen exFAT físico ni prueba de desconexión; sin prueba manual en display real.

## Review Focus

- **Alias de volumen/junction:** rechazado antes de escribir comprobando cada componente con `lstat` + atributo reparse, canonicalizando con `realpath` y comparando con `samefile`/normalización; prueba con junction real (`mklink /J`) y raíces anidadas.
- **Archivo que cambia entre análisis y publicación:** el plan lleva hash esperado de origen y estado esperado del destino (metadatos internos no serializados); el ejecutor revalida tamaño/hash del origen durante la copia, metadatos antes/después, y presencia/hash del destino antes de retener/publicar; si algo cambió conserva el destino y reporta fallo.
- **Destino lleno al conservar una versión:** `Versions.retain` copia con `xb` exclusivo, `fsync` y limpia el parcial si falla; el fallo deja el original intacto, elimina el temporal propio y aborta la intención; probado con fallos inyectados (no se llenó un disco real). No se probó un disco realmente lleno.
- **Caída después de publicar y antes de actualizar SQLite:** el journal registra `published` antes de verificar/finalizar; un fallo posterior deja la intención pendiente y bloquea nuevas ejecuciones del perfil. **No existe reconciliación automática**, por lo que este punto queda parcialmente cubierto (detección/bloqueo sí; recuperación automática no).
- **Otra implementación con recuperación pendiente / marcador ajeno:** `.folder-sync-lab` sin `owner.json` o con contenido distinto bloquea escaneo y ejecución; el mutex común impide operaciones concurrentes entre implementaciones (verificado en el nombre aislado y observado con proceso Rust externo ocupando el nombre global).

## Matriz de aceptación

| Requisito / caso | Evidencia | Estado |
| --- | --- | --- |
| Escenarios compartidos válidos contra schema; activos coinciden con `plan` | `tests/test_scenarios.py` (5 pruebas) | Verificado |
| Unidireccional: solo A copia/crea, igual hash unchanged, distinto replace aunque B más reciente, solo B retenido, conflictos y rutas peligrosas bloquean, `two_way` bloqueado | `tests/test_planner.py` (22 pruebas) | Verificado |
| Escáner Windows real: streaming SHA-256, vacíos, cero bytes, Unicode/espacios, ocultos, junction/reparse no seguido, acceso denegado como incidencia, volumen | `tests/test_scanner.py` (15 pruebas) | Verificado (solo NTFS temporal) |
| SQLite: perfiles, baseline, migraciones 1→3, rollback con fallo inyectado, rechazo de esquema ajeno/futuro | `tests/test_store.py` (12) y `test_journal.py` (11) | Verificado |
| Copia segura, versiones, marcador propio, solo-destino, origen/destino cambiados, pausa/cancelación, fallos antes/después de publicar, cero bytes | `tests/test_executor.py` (20) | Verificado con fallos inyectados; disco lleno real no probado |
| Bloqueo entre procesos: exclusión, liberación y estado abandonado | `tests/test_lock.py` con nombre aislado + proceso hijo | Verificado en nombre aislado; test de nombre compartido omitido por proceso externo |
| CLI: help/version, analyze humana/JSON sin escrituras, sync real, segunda pasada, bloqueo por incidencias y mutex | `tests/test_cli.py` (8) + smoke manual temporal | Verificado |
| UI PySide6: análisis, resumen, tabla, sync en hilo, bloqueo por incidencias | `tests/test_ui.py` en `.venv`, `QT_QPA_PLATFORM=offscreen` | Verificado headless; display real no probado |
| Recuperación automática tras caída / reconciliación journal-temporal-versión | Journal durable y bloqueo por pendiente probados; no hay reconciliador | **Pendiente** |
| Bidireccional y conflictos | Bloqueado explícitamente; sin implementar | **Pendiente / bloqueado por alcance** |
| exFAT físico y desconexión de unidad | Código acepta NTFS/exFAT; sin volumen físico autorizado | **Pendiente** |
| Rutas > MAX_PATH | Sin prueba específica | **Pendiente** |
| Empaquetado PyInstaller / instalador | Sin PyInstaller ni build ejecutado | **Pendiente** |
| Prueba manual de escritorio en pantalla real | Solo offscreen automatizado | **Pendiente** |

## Decisiones y límites registrados

- Esquema SQLite propio por archivo con `application_id = 1179864130` y `user_version = 3` (misma forma de tablas que la referencia: `profiles`, `runs`, `baseline`, `journal`); nunca adopta bases ajenas o de versión futura.
- Temporales de publicación hermanos del destino (`.folder-sync-lab.tmp-<32hex>`), coherentes con el requisito de temporal en el mismo directorio; el journal valida que el temporal esté en el mismo directorio relativo que el destino.
- `abort_intent` es una adición deliberada para fallos/cancelaciones limpios antes de publicar: elimina el temporal propio y borra la intención para no bloquear el perfil; tras publicar nunca se aborta.
- Se conserva la fecha de modificación del origen al publicar (mejor esfuerzo con `os.utime`); no se replican ACL, propietarios, flujos NTFS, atributos especiales ni EFS.
- `FOLDER_SYNC_LAB_TEST_LOCK_NAME` y el parámetro `name` del mutex existen solo para aislar pruebas automatizadas en una máquina donde otras implementaciones pueden estar ejecutándose; el valor por defecto en producción es siempre `Global\FolderSyncLab.Execution.v1`.
- No se implementó recuperación automática; un perfil con intención pendiente queda bloqueado y requiere intervención/reconciliación futura.
- La UI no tiene historial persistente detallado ni paginación virtualizada; no se probó con listas enormes ni en display real.

## Criterio de salida

Este port no se declara con paridad completa. Para cerrarlo harían falta: reconciliador de recuperación con pruebas de caída, bidireccional con base y conflictos, empaquetado PyInstaller verificado con Qt, pruebas físicas exFAT/desconexión/rutas largas y prueba manual de la UI en Windows real. El alcance unidireccional del motor, CLI, SQLite, journal, mutex y dashboard mínimo está implementado y verificado según la matriz anterior.
