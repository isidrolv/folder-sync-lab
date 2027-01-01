# Folder Sync Lab — Python + PySide6 (port independiente)

Port autónomo en Python del laboratorio: motor unidireccional A → B, CLI, persistencia SQLite, journal durable, bloqueo Win32 y dashboard mínimo en PySide6. **No invoca el motor Rust ni comparte código con otras implementaciones.**

## Estado real (2026-12-31)

Verificado ejecutando pruebas y smoke real con carpetas temporales:

- **Motor y planificador:** plan unidireccional conforme a `spec/scenarios/*.json` validados con JSON Schema; `two_way` se bloquea explícitamente con incidencia y cero operaciones.
- **Escáner Windows real:** SHA-256 por streaming (bloque 1 MiB), directorios vacíos, archivos de cero bytes, Unicode/espacios, ocultos; reparse points/junctions no se siguen; rutas iguales/anidadas o con junction se rechazan; incidencias de acceso; identidad/capacidad de volumen (NTFS/exFAT, `shutil.disk_usage`).
- **Persistencia SQLite:** perfiles, runs, baseline y journal con `sqlite3` de stdlib, `application_id = 1179864130`, `user_version = 3`, migraciones 1→3, transacciones `BEGIN IMMEDIATE` y rollback probado con fallo inyectado.
- **Ejecutor seguro:** temporal exclusivo hermano del destino (`.folder-sync-lab.tmp-<32hex>`), copia por bloques, fsync, verificación SHA-256 del temporal, revalidación de origen y destino, publicación con `os.replace`, nunca trunca el destino, conserva solo-destino, versiones anteriores en `.folder-sync-lab/versions`, marcador `owner.json`, pausa/cancelación cooperativa y resumen final.
- **Journal durable:** intenciones por operación (`intent → temporary_verified → published → finalized`). Una intención pendiente bloquea nuevas ejecuciones del perfil.
- **Bloqueo entre procesos:** mutex Win32 `Global\FolderSyncLab.Execution.v1` vía ctypes; prueba de exclusión, liberación y estado abandonado con proceso hijo (ver nota sobre el nombre global más abajo).
- **CLI:** `python -m folder_sync analyze <left> <right> [--json]`, `sync <left> <right>`, `--help`, `--version`.
- **UI PySide6:** dashboard mínimo en `src/folder_sync/ui/` con selección de carpetas, unidades, resumen, tabla de plan, progreso, pausar/reanudar, cancelar e historial de la sesión. **Validada en modo headless (`QT_QPA_PLATFORM=offscreen`) con PySide6 6.12.0 en `.venv`; no se probó manualmente en pantalla real.**

Pendiente / no implementado (ver límites abajo): bidireccional, reconciliación automática de recuperación tras caída, empaquetado PyInstaller, prueba física en exFAT/desconexión, rutas > MAX_PATH y prueba manual de la ventana en display real.

## Estructura

```text
implementations/python-pyside/
├── pyproject.toml
├── README.md
├── src/folder_sync/
│   ├── __init__.py, __main__.py, cli.py
│   ├── core/
│   │   ├── model.py        Entry/Snapshot/Baseline/Operation/SyncPlan estrictos
│   │   ├── planner.py      plan(), valid_path(), valid_temporary_for()
│   │   ├── scanner.py      escaneo real Windows + SHA-256 streaming
│   │   ├── paths.py        validate_pair(), reparse/junctions, anidamiento
│   │   ├── volume.py       VolumeInfo (identidad Win32 + shutil.disk_usage)
│   │   ├── store.py        Store, Profile, VerifiedEntry (SQLite)
│   │   ├── journal.py      JournalStage, JournalIntent
│   │   ├── executor.py     Execution, execute(), RunSummary, ProgressEvent
│   │   ├── stream.py       copia/verificación por bloques, hash seguro
│   │   ├── backup.py       Versions (.folder-sync-lab/versions + owner.json)
│   │   ├── lock.py         mutex Win32, LabGuard
│   │   ├── control.py      RunControl (pausa/cancelación cooperativa)
│   │   ├── preview.py      analyze_folders()/analyze_pair()
│   │   ├── appstate.py     %LOCALAPPDATA% DB + id de perfil
│   │   ├── fsmeta.py       atributos Windows, timestamps, apertura segura
│   │   └── errors.py       jerarquía SyncError
│   ├── windows/native.py   ctypes: CreateFileW, volumen, CreateMutexW, etc.
│   └── ui/main_window.py   dashboard PySide6 (QThread + señales)
└── tests/                  pytest: planner, scenarios, scanner, store, journal,
                            executor, lock, cli, ui
```

Dependencias: **el motor y la CLI solo usan la biblioteca estándar** (`sqlite3`, `hashlib`, `ctypes`, `shutil`, `threading`, `argparse`, `json`). La UI requiere `PySide6==6.12.0` (extra `ui`). Pruebas: `pytest` y `jsonschema` (extra `test`).

## Comandos

Desde `implementations/python-pyside`:

```powershell
# Pruebas con Python del sistema (PySide6 ausente: tests de UI se omiten)
$env:PYTHONPATH = "src"
python -m pytest

# Pruebas completas incluyendo UI con el entorno local .venv (PySide6 6.12.0)
.\.venv\Scripts\python.exe -m pytest
$env:QT_QPA_PLATFORM = "offscreen"
.\.venv\Scripts\python.exe -m pytest tests/test_ui.py -v

# CLI
python -m folder_sync --version
python -m folder_sync --help
python -m folder_sync analyze C:\ruta\origen C:\ruta\destino
python -m folder_sync analyze C:\ruta\origen C:\ruta\destino --json
python -m folder_sync sync C:\ruta\origen C:\ruta\destino

# UI (con PySide6 instalado en .venv)
$env:PYTHONPATH = "src"
.\.venv\Scripts\python.exe -m folder_sync.ui
```

- `analyze` es solo lectura, adquiere el mutex del laboratorio y emite un resumen legible o JSON con `{plan, left_volume, right_volume}`; `plan` usa exactamente las claves del contrato compartido.
- `sync` valida, analiza, crea/actualiza el perfil y ejecuta el plan. Devuelve `0` si no hay fallos, `1` ante error/fallos y `130` si se cancela con Ctrl+C.
- La base SQLite se guarda por defecto en `%LOCALAPPDATA%\FolderSyncLab\python-pyside\state.db`; puede sobreescribirse con `FOLDER_SYNC_LAB_DB` (útil en pruebas/smoke).
- `FOLDER_SYNC_LAB_TEST_LOCK_NAME` es un gancho **solo para pruebas aisladas**: sustituye el nombre del mutex para no chocar con otras implementaciones que puedan estar ejecutándose en la misma máquina. En uso normal nunca se define y se usa `Global\FolderSyncLab.Execution.v1`.

## Decisiones y reglas de seguridad

- **Plan unidireccional:** solo en A → `copy_new`/`create_directory`; igual hash → `unchanged`; distinto hash → `replace` aunque B sea más reciente; solo en B → `unchanged` retenido; colisión archivo/directorio, ruta inválida/reservada, duplicado case-insensitive o `issues` de escaneo → plan con incidencias y **cero escrituras**; `two_way` → incidencia explícita y cero operaciones.
- **Rutas:** solo unidades locales con letra; se rechaza cualquier componente reparse en la cadena y raíces iguales/anidadas usando `realpath`, `samefile` y normalización, no solo prefijos de texto. La identidad de volumen (`\\?\Volume{GUID}\:serial`) se verifica antes/después del escaneo y contra el perfil guardado; si cambia se bloquea.
- **Temporales y publicación:** temporal exclusivo en el **mismo directorio** que el destino (`.` + `.folder-sync-lab.tmp-<uuid32>`), copiado por bloques, `flush` + `fsync`, verificado por relectura SHA-256, metadatos de origen comprobados antes/después y publicado con `os.replace`. El destino jamás se trunca ni se sobrescribe si el origen o el destino cambiaron desde el análisis.
- **Versiones:** antes de reemplazar se copia el destino actual a `.folder-sync-lab/versions/<ruta>.<timestamp_ns>.bak` con `fsync`. `.folder-sync-lab` solo se crea al ejecutar y solo se usa si `owner.json` contiene exactamente `folder-sync-lab`; una carpeta ajena con ese nombre bloquea el escaneo y la ejecución.
- **Journal y fallos:** cada operación registra intención durable antes de crear el temporal y avanza etapas (`intent`, `temporary_verified`, `published`, `finalized`). Si falla o se cancela **antes** de publicar, el ejecutor elimina su temporal y borra la intención (`abort_intent`), dejando el destino intacto y el perfil utilizable. Si falla **después** de publicar (verificación posterior, fallo de SQLite al finalizar, caída), la intención queda pendiente en `published` y bloquea nuevas ejecuciones del perfil: **no hay reconciliador automático todavía**; se requiere recuperación manual.
- **Concurrencia:** una sola operación por thread/instancia gracias al mutex; el `Store` es seguro entre hilos (`check_same_thread=False` + `RLock`) para el worker de la UI.
- **UI:** los workers (`QThread`) realizan análisis y ejecución fuera del hilo gráfico; las señales de progreso se limitan a ~10 Hz sin omitir estados terminales; el análisis no muestra porcentaje ficticio; los errores se muestran como texto; la tabla y el historial son de la sesión (el historial persistente detallado aún no se implementa). Antes de sincronizar se reanaliza y se compara el plan para detectar cambios.

## Límites honestos

- **Bidireccional:** no implementado; bloqueado explícitamente (no hay base ni resolución de conflictos). Los escenarios `two_way` planificados no se ejecutan.
- **Recuperación tras caída:** journal durable y bloqueo por intención pendiente sí; reconciliación/limpieza automática de temporales/versiones y reanudación **no**. Un fallo después de publicar deja el perfil bloqueado.
- **exFAT:** el código acepta el sistema de archivos y muestra su identidad, pero no se probó en un volumen exFAT físico autorizado; solo NTFS en carpetas temporales.
- **Desconexión física / cortes de energía:** no probados; no se promete durabilidad absoluta ante cachés de hardware o extracción física.
- **Rutas largas (> MAX_PATH):** no probadas específicamente; se usan APIs Unicode de Python/Win32 sin una estrategia `\\?\` adicional verificada.
- **Empaquetado:** `pyproject.toml` define metadatos y scripts, pero **no se ejecutó PyInstaller ni se generó instalador/ejecutable**; no hay build de distribución verificado.
- **UI:** validada headless con Qt offscreen; **no probada manualmente en pantalla real** ni con escalado 100/150 %, teclado o diálogos nativos.
- **Bloqueo global:** durante la validación inicial, un proceso externo `folder-sync-lab.exe` (implementación Rust) mantenía `Global\FolderSyncLab.Execution.v1`; por eso `test_shared_lab_mutex_blocks_other_processes` se omitió (97 passed, 1 skipped) y el smoke/CLI usó el mutex aislado de pruebas. Al cerrarse esa instancia se repitió la suite completa: **98 passed, 0 skipped**, incluida la prueba del mutex global. La exclusión entre procesos, liberación y estado abandonado también se verificaron con nombre de prueba aislado.
- **Historial:** la UI guarda un historial en memoria de la sesión; SQLite guarda perfiles/runs/baseline/journal, pero no un historial detallado con resultados e incidencias.
- **Metadatos:** se conserva la fecha de modificación cuando el sistema lo permite; no se replican ACL, propietarios, atributos especiales, flujos NTFS ni EFS.
