# Folder Sync Lab — Ruby GTK3 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Entregar el port Ruby del motor Folder Sync Lab (planificador, escáner Windows, SQLite, ejecutor seguro, bloqueo entre procesos y CLI) con pruebas Minitest y smoke real en carpetas temporales; la UI GTK3 queda explícitamente bloqueada si el gem/runtime no están disponibles.

**Architecture:** `lib/folder_sync/core/` concentra reglas puras, control cooperativo, modelo, escenarios, SQLite/journal, versiones, ejecutor y CLI. `lib/folder_sync/windows/` aísla Fiddle/Win32 (atributos, volúmenes, rutas, escáner, publicación y mutex). `lib/folder_sync/ui/` contiene solo el punto de entrada GTK3 marcado como no ejecutado. Las pruebas viven en `test/` con Minitest y `Dir.mktmpdir`.

**Tech Stack:** Ruby 4.0.6 x64-mingw-ucrt, Bundler 4.1.1, SQLite vía gem `sqlite3` 2.9.6, Minitest 6.0.6, Rake 13.4.2, Fiddle 1.1.8 (Win32), JSON/Digest/FileUtils/SecureRandom de stdlib. GTK3/Ruby-GNOME planificado (`gtk3` 4.4.0) pero ausente en el entorno.

**Spec:** `../specs/2026-11-16-folder-sync-design.md` (leer completo antes de ejecutar).

**Estado:** motor + CLI + pruebas implementados y ejecutados en NTFS temporal; suite completa 97 runs / 567 assertions PASS (`bundle exec rake test`). UI GTK3 **bloqueada/no verificada** (gem `gtk3` y runtime GTK3 ausentes, no instalados); bidireccional bloqueada explícitamente; reconciliador de recuperación tras caída no implementado. El mutex común estuvo ocupado por un proceso Rust externo durante la sesión: el contrato de nombre compartido y el fallo cerrado se verificaron contra él, y la mecánica completa de exclusión entre procesos/abandono con un nombre de prueba aislado. Consultar `implementations/ruby-gtk/README.md` para detalle de decisiones y límites.

## Global Constraints

- Windows 11 x64 como objetivo inicial.
- Unidireccional por defecto; bidireccional habilitable (en este port queda bloqueada con incidencia explícita y cero escrituras).
- Sin propagación automática de eliminaciones en ninguna dirección; archivos solo-destino se conservan.
- Conservar versiones anteriores al reemplazar; nunca truncar el destino ni borrar primero el original.
- SHA-256 por streaming; no asumir igualdad por tamaño y fecha.
- No seguir enlaces simbólicos, junctions, puntos de reanálisis, EFS, offline o placeholders de nube.
- Una operación activa del laboratorio mediante el mutex común `Global\FolderSyncLab.Execution.v1` entre las seis versiones.
- Copia, verificación, persistencia y recuperación fuera del hilo de interfaz (el motor no depende de GTK; la UI queda pendiente).
- Pruebas con carpetas temporales (`Dir.mktmpdir`); nunca operar sobre datos personales.
- No instalar software ni cambiar configuración global sin autorización.
- No declarar UI ni funcionalidad terminada si solo hay código sin ejecutar; UI GTK3 no verificada.
- No prometer durabilidad absoluta ante fallos físicos; aplicar el modelo de fallos del diseño.

## Review Focus

- **Misma ruta mediante alias de volumen o junction**: rechazar antes de escribir. Evidencia: `test_reject_same_or_nested_root`, `test_reject_unc_and_non_local_roots`, `test_reject_junction_alias`, `test_nested_junction_is_not_followed`.
- **Archivo que cambia entre análisis y publicación**: conservar destino y reportar incidencia. Evidencia: `test_changed_source_keeps_destination_untouched_on_new_file`, `test_changed_source_same_size_after_analysis_keeps_destination_untouched`, `test_destination_changed_since_analysis_blocks_replace`, `test_locked_source_fails_without_publishing_or_leaving_pending_intent`.
- **Destino lleno al conservar una versión**: mantener original y no marcar éxito. Implementado limpiando parciales propios y sin tocar destino; no se llenó un disco real (pendiente de validación física). Rollback SQLite verificado con trigger inyectado.
- **Caída después de publicar pero antes de actualizar SQLite**: reconciliar sin duplicar ni perder versiones. Journal durable deja la intención pendiente y bloquea nuevas ejecuciones; **reconciliador automático pendiente**; no se declara éxito ni se actualiza baseline en ese caso.
- **Otra implementación con recuperación pendiente / área interna ajena**: bloquear, no apropiarse de registro privado ni de `.folder-sync-lab`. Evidencia: `test_internal_folder_without_marker_blocks_execution`, `test_internal_folder_with_foreign_marker_blocks_execution`, `test_profile_cannot_change_while_recovery_is_pending`, `test_internal_name_collision_is_reported_without_writes`, mutex común compartido.

## Entorno validado y comandos

Comprobaciones del 2026-12-31 en este equipo (sin instalar nada global):

- `ruby --version` → `ruby 4.0.6 (2026-07-14 revision 03b6d3f889) +PRISM [x64-mingw-ucrt]`.
- `gem list --local` → `sqlite3 2.9.6 x64-mingw-ucrt`, `minitest 6.0.6`, `rake 13.4.2`, `fiddle 1.1.8`, `json 2.21.2 (default 2.18.0)`, `bundler 4.1.1`; **sin `gtk3`**.
- `bundle install --local` → `Bundle complete! 3 Gemfile dependencies, 6 gems now installed` (solo gems locales; generó `Gemfile.lock`; sin descargas de red).
- Volumen temporal de prueba: NTFS (`GetVolumeInformationW`), espacio leído con `GetDiskFreeSpaceExW`.

Comandos desde `implementations/ruby-gtk`:

```powershell
bundle exec rake test
ruby -Ilib -Itest test/planner_test.rb
ruby -Ilib -Itest test/scenarios_test.rb
ruby -Ilib -Itest test/control_test.rb
ruby -Ilib -Itest test/scanner_test.rb
ruby -Ilib -Itest test/store_test.rb
ruby -Ilib -Itest test/journal_test.rb
ruby -Ilib -Itest test/executor_test.rb
ruby -Ilib -Itest test/lock_test.rb
ruby -Ilib -Itest test/cli_test.rb
ruby bin/folder-sync-lab --help
ruby bin/folder-sync-lab --version
ruby bin/folder-sync-lab analyze <left> <right> --json
ruby bin/folder-sync-lab sync <left> <right> --db <temp>\state.db --json
```

## Tareas RED/GREEN

### Tarea 1 — Contrato de escenarios, modelo y planificador puro

**Files:** `lib/folder_sync/core/{model,planner,scenario}.rb`, `test/{planner,scenarios}_test.rb`, `test/support/schema_validator.rb`.

**Interfaces:** `Planner.plan(left, right, baseline: nil, mode: :one_way) -> SyncPlan`; `Scenario.load_file(path) -> Suite`; `SyncPlan#to_h`/`from_h` con claves del schema `scenario-v1`.

- [x] Validar `spec/scenarios/unidirectional.json` y `bidirectional.json` contra `spec/schemas/scenario-v1.schema.json` con un validador local del subconjunto JSON Schema usado (sin gems nuevas) y casos negativos de timestamp/nanos/propiedad desconocida/hash mayúscula.
- [x] RED/GREEN: 21 casos de planificador (solo A, solo B retenido, igual hash, distinto hash con B más reciente, directorios, conflictos archivo/directorio, padres implícitos, rutas peligrosas/reservadas, duplicados case-insensitive, hash inválido, nanos inválidos, issues bloquean escrituras, TwoWay bloqueado, overflow u64). Evidencia: `test/planner_test.rb` 21 runs / 156 assertions PASS; `test/scenarios_test.rb` 5 runs / 28 assertions PASS. (No se capturó un RED separado del planificador; tests y código se añadieron en la misma iteración.)
- [x] GREEN: los 3 escenarios activos unidireccionales coinciden exactamente; los 2 `planned` bidireccionales se validan de formato y el planificador TwoWay devuelve incidencia y operaciones vacías.

### Tarea 2 — Control cooperativo de pausa y cancelación

**Files:** `lib/folder_sync/core/control.rb`, `test/control_test.rb`.

**Interfaces:** `RunControl#pause`, `#resume`, `#cancel`, `#checkpoint` (bloquea en pausa hasta reanudar/cancelar; cancelación pegajosa; `Cancelled`).

- [x] RED/GREEN: 4 tests con hilos (pausa bloquea, cancelar despierta pausa, cancelar es pegajoso, checkpoint por defecto). Evidencia: 4 runs / 8 assertions PASS.

### Tarea 3 — Rutas, volumen y escáner Windows real

**Files:** `lib/folder_sync/windows/{native,volume,paths,scanner}.rb`, `test/scanner_test.rb`, `test/support/win32_helpers.rb`.

**Interfaces:** `Paths.validate_pair(left, right) -> ValidatedPair`; `ValidatedRoot#verify_identity`; `Volume.for_path(path)` / `Volume.info(root)`; `Scanner.scan(validated_root, control) -> Snapshot`.

- [x] RED observado: 12 tests de escáner fallaron/erraron contra stubs (`NotImplementedError`, `root validation is not implemented`).
- [x] Implementar Fiddle Win32: `GetFileAttributesW`/`SetFileAttributesW`, `GetVolumePathNameW`, `GetDriveTypeW`, `GetVolumeNameForVolumeMountPointW`, `GetVolumeInformationW`, `GetDiskFreeSpaceExW`.
- [x] GREEN: 14 runs / 69 assertions PASS con carpetas temporales: raíces iguales/anidadas/UNC, alias con junction (`mklink /J`), identidad de volumen, Unicode/espacios/ocultos/directorios vacíos, archivo bloqueado con `CreateFileW` share 0 como incidencia, cambio con mismo tamaño/fecha detectado por SHA-256, fracción de tiempo NTFS preservada, `.folder-sync-lab` raíz sin marcador reportado, `.folder-sync-lab` anidado como dato de usuario, área propia omitida, junction anidado no seguido, cancelación sin escrituras.
- [ ] exFAT físico y desconexión real: pendientes de validación específica (el código acepta NTFS/exFAT; solo se probó NTFS temporal).

### Tarea 4 — Persistencia SQLite local y journal durable

**Files:** `lib/folder_sync/core/store.rb`, `test/{store,journal}_test.rb`.

**Interfaces:** `Store.open(path)`, `save_profile`, `load_profile`, `begin_run`, `load_baseline`, `commit_verified`, `record_intent`, `advance_intent`, `pending_intents`, `finalize_intent`, `discard_intent`; schema v3 con `application_id = 1179864130`.

- [x] RED observado: 12 tests de store y 11 de journal fallaron contra el stub (`SQLite store is not implemented`).
- [x] Implementar migraciones transaccionales v1/v2→v3, WAL + `synchronous FULL`, `foreign_keys ON`, transacciones `IMMEDIATE`, validación de perfiles/rutas/hashes, invalidación de runs/baseline al cambiar perfil, bloqueo por journal pendiente.
- [x] GREEN: store 13 runs / 39 assertions PASS (roundtrip, default one-way, perfil inválido, baseline solo verificado, upgrade v1, bases separadas, rollback con trigger inyectado, cambio de perfil invalida runs/base, schema ajeno/futuro rechazado, entradas inseguras rechazadas, ausencia verificada, runs duplicados). Journal 11 runs / 49 assertions PASS (migración v2, persistencia tras reinicio, transiciones ordenadas, perfil bloqueado con recuperación pendiente, una intención pendiente, runs obsoletos/pendientes no actualizan base, finalización fallida conserva registro/base previa, intenciones inválidas/duplicadas rechazadas, descarte seguro solo antes de publicar).

### Tarea 5 — Versiones, publicación segura y ejecutor

**Files:** `lib/folder_sync/core/{versions,executor}.rb`, `lib/folder_sync/windows/publish.rb`, `test/executor_test.rb`.

**Interfaces:** `Execution` (plan, store, run_id, profile_id, left, right, control, snapshots opcionales); `Executor.execute(execution) { |ProgressEvent| } -> RunSummary`; `Versions.open`, `retain`, `used_bytes`; `Publish.publish(temp, dest, replace:)`.

- [x] RED observado: 17 tests de ejecutor fallaron contra el stub (`executor is not implemented`).
- [x] Implementar temporal exclusivo hermano `.fsl-tmp-<pid>-<16 hex>`, copia por bloques 1 MiB, SHA-256 antes/durante/después, revalidación de origen y destino contra snapshots/estado, `MoveFileExW` con `WRITE_THROUGH` (solo `replace` con `REPLACE_EXISTING`), retención de versión previa, marcador `owner.json`, pausa/cancelación, mtime best-effort, journal y baseline transaccionales.
- [x] GREEN: 20 runs / 141 assertions PASS (copia nueva verificada, directorios Unicode/espacios, reemplazo conserva versión anterior, solo-destino preservado, origen cambiado en copia nueva y en reemplazo mismo tamaño, destino cambiado/aparecido tras análisis, destino-only conservado, cancelación conserva publicados, cancelación entre bloques descarta temporal y no toca destino, pausa no publica hasta reanudar, plan con issues no copia, carpeta interna sin marcador/ajena bloquea, segunda ejecución sin cambios, cero bytes sin división, archivo > buffer verificado, origen bloqueado no publica ni deja intención pendiente, mtime preservado, ruta de operación insegura rechazada).
- [ ] Disco lleno real, fallo de energía, desconexión física y reconciliador de caída: pendientes; journal deja pendiente y bloquea, sin recuperación automática.

### Tarea 6 — Bloqueo entre procesos Win32

**Files:** `lib/folder_sync/windows/lock.rb`, `test/lock_test.rb`, `test/support/lock_child.rb`.

**Interfaces:** `Lock.acquire(timeout_ms = 0) -> Guard`; `Guard#was_abandoned?`, `#release`, `#released?`; `Lock.with_lock(timeout_ms) { |guard| }`; nombre `Global\FolderSyncLab.Execution.v1`.

- [x] RED observado: 3 tests fallaron contra el stub (`lab lock is not implemented`).
- [x] Implementar Fiddle `CreateMutexW`/`WaitForSingleObject`/`ReleaseMutex`/`CloseHandle`, guardia ligada al hilo, adquisición recursiva bloqueada, timeout → `Changed("Another synchronization is active")`, `WAIT_ABANDONED` expuesto.
- [x] GREEN: `test/lock_test.rb` 4 runs / 18 assertions PASS. El test del nombre compartido comprueba `Global\FolderSyncLab.Execution.v1` y, si el mutex está libre, adquiere/libera; si otro proceso lo posee, exige `Changed("Another synchronization is active")`. La mecánica completa entre procesos (hijo bloqueado, hijo adquiere al liberar, abandono con `WAIT_ABANDONED`, guardia ligada al hilo) se ejecutó con un nombre de prueba aislado porque durante toda la sesión un `folder-sync-lab.exe` Rust externo (PID 21732, lanzado desde explorer, lectura activa de ~35 GB) mantuvo el mutex común. Cuando el proceso externo libere el mutex, el mismo test usa automáticamente el nombre compartido real.

### Tarea 7 — CLI y smoke real

**Files:** `bin/folder-sync-lab`, `lib/folder_sync/core/cli.rb`, `test/cli_test.rb`.

**Interfaces:** `folder-sync-lab analyze <left> <right> [--json]`; `folder-sync-lab sync <left> <right> [--db PATH] [--json]`; `--help`; `--version`; lock común; cancelación con Ctrl+C.

- [x] `--help` y `--version` verificados con el binario real: `test/cli_test.rb` 5 runs / 59 assertions PASS (`folder-sync-lab 0.1.0 (Ruby 4.0.6)`).
- [x] `test_real_bin_fails_closed_while_shared_mutex_is_held`: el binario real `ruby bin/folder-sync-lab analyze ...` devolvió exit 1 y `error: Another synchronization is active` mientras el mutex común estaba ocupado (verificado contra el proceso Rust externo y también con guardia propia cuando el mutex está libre).
- [x] Smoke con carpetas temporales: `analyze --json` (sin crear `.folder-sync-lab`), `sync --db <temp>`, hashes SHA-256 iguales en origen/destino, `solo-destino.txt` conservado, marcador `owner.json`, segunda ejecución `transfer_bytes=0` y todo `unchanged`. En la sesión se ejecutó con el mismo código CLI en un subproceso usando un nombre de mutex de prueba aislado (`test/support/cli_runner.rb`) porque el proceso Rust externo retenía el mutex común; el binario real sin aislamiento queda pendiente de repetir cuando el mutex esté libre (mismo comando `ruby bin/folder-sync-lab ...`).

### Tarea 8 — UI GTK3 (BLOQUEADA, no ejecutada)

**Files:** `lib/folder_sync/ui/gtk_app.rb`.

- [ ] Verificar toolchain GTK3: **ausente** (`gem list` sin `gtk3`; runtime GTK3 no disponible). No se instaló MSYS2/GTK ni se cambió configuración global.
- [ ] No se sustituyó por otra UI. El archivo solo declara `GtkApp.available?`/`GtkApp.run` y lanza `GtkUnavailable`; no es interfaz funcional y no se incluye como prueba pasada.
- [ ] Dashboard, selector de carpetas, progreso, perfiles/historial y distribución GTK: pendientes de autorización/instalación de GTK3 y verificación real.

### Tarea 9 — Documentación y aceptación del port

**Files:** `implementations/ruby-gtk/README.md`, este plan.

- [x] Documentar estado real, comandos, decisiones, dependencias/versiones y límites honestos.
- [x] Registrar que no se descargaron dependencias (`bundle install --local`).
- [x] No hacer commits ni push; no tocar Rust, README raíz, `docs/progress.md`, `docs/windows-build-matrix.md` ni `mkdocs.yml`.

## Matriz de aceptación

| Caso | Estado | Evidencia / límite |
| --- | --- | --- |
| Escenarios compartidos válidos contra schema y activos coinciden | Verificado | `test/scenarios_test.rb` |
| Planificador unidireccional (≥15 casos) | Verificado | `test/planner_test.rb` (21 casos) |
| TwoWay bloqueado explícitamente | Verificado | `test/planner_test.rb`, `test/scenarios_test.rb` |
| Escáner NTFS temporal (SHA-256, Unicode, ocultos, junctions, bloqueos, volumen) | Verificado | `test/scanner_test.rb` |
| Raíces iguales/anidadas/alias junction/UNC rechazadas | Verificado | `test/scanner_test.rb` |
| SQLite schema v3, migraciones, roundtrip, rollback inyectado | Verificado | `test/store_test.rb` |
| Journal durable y bloqueo por recuperación pendiente | Verificado | `test/journal_test.rb` |
| Ejecutor: copia segura, versión previa, solo-destino, cero bytes, pausa/cancelación, issues, carpeta ajena | Verificado | `test/executor_test.rb` |
| Origen/destino revalidados y sin tocar destino ante cambio | Verificado | `test/executor_test.rb` |
| Bloqueo mutex común entre procesos | Verificado (mecánica y fail-closed real); nombre compartido ocupado por Rust externo | `test/lock_test.rb` 4/18 PASS; adquisición real → `Changed`; mecánica completa con nombre aislado |
| CLI analyze/sync smoke con hashes iguales y solo-destino conservado | Verificado con runner aislado; binario real fail-closed verificado; smoke del binario real pendiente de mutex libre | `test/cli_test.rb` 5/59 PASS y smoke manual |
| UI GTK3 funcional | **Bloqueado / no verificado** | `gtk3` y GTK3 ausentes; sin sustitución |
| Bidireccional | **Bloqueado** | Incidencia explícita; escenarios `planned` solo formato |
| Recuperación automática tras caída | **Pendiente** | Journal bloquea; sin reconciliador |
| exFAT físico, desconexión física, disco lleno real | **Pendiente** | No disponibles / no simulados |
| Instalador / build de escritorio | **Pendiente** | Sin empaquetado GTK |

## Resultados de verificación (2026-12-31)

- `bundle install --local` → `Bundle complete! 3 Gemfile dependencies, 8 gems now installed` (fiddle 1.1.8 y json 2.21.2 declarados en gemspec; sin red).
- `bundle check` → `The Gemfile's dependencies are satisfied`.
- `bundle exec rake test` → `97 runs, 567 assertions, 0 failures, 0 errors, 0 skips`.
- `ruby -Ilib -Itest -e 'Dir["test/*_test.rb"].sort.each { |f| require File.expand_path(f) }'` → `97 runs, 567 assertions, 0 failures, 0 errors, 0 skips`.
- Desglose: planner 21/156, scenarios 5/28, control 4/8, scanner 14/69, store 13/39, journal 11/49, executor 20/141, lock 4/18, cli 5/59.
- Smoke manual (runner CLI aislado por mutex externo): `analyze --json` → `copy_new` para `notas.txt` y `sub carpeta/ñandú.txt`, `create_directory` para `sub carpeta`, `unchanged` para `same.txt` y `solo-destino.txt`, `transfer_bytes=7`, sin `.folder-sync-lab`; `sync` → `completed=3 failed=0 skipped=2 copied_bytes=7 cancelled=false`; hashes iguales (`notas.txt` `b221d9db…`, `ñandú.txt` `ba7816bf…`, `same.txt` `af5d4bb6…`), `solo-destino.txt` conservado, `owner.json="folder-sync-lab"`; segundo `analyze` → `transfer_bytes=0`, todo `unchanged`.
- Binario real: `ruby bin/folder-sync-lab analyze ... --json` → exit 1, `error: Another synchronization is active` (mutex común retenido por `folder-sync-lab.exe` Rust PID 21732).
- UI GTK3: no ejecutada; `GtkApp.run` lanza `GtkUnavailable`; sin pruebas de UI.

## Dependencias y decisiones de entorno

- Sin descargas: todas las gems usadas ya estaban instaladas; `bundle install --local` generó `Gemfile.lock` local.
- No se instaló GTK3/MSYS2 ni se modificó PATH/registro; UI bloqueada.
- SQLite con `sqlite3` 2.9.6 preinstalado (extensión nativa x64-mingw-ucrt), `application_id` 1179864130 y schema v3 privados del port.
- Fiddle directo contra `kernel32.dll` para atributos, volúmenes, publicación y mutex; sin comandos shell en el motor (solo los tests crean junctions con `cmd.exe /D /C mklink /J` usando ruta absoluta a `System32\cmd.exe`).
- Rutas JSON con `/`; adaptación a `\` solo en la capa Win32/Fiddle.
- Temporal del ejecutor hermano del destino (`.fsl-tmp-<pid>-<16hex>`) en lugar de dentro de `.folder-sync-lab`: cumple "temporal único junto al destino" y el journal privado valida ese patrón.
- El journal descarta una intención solo si la operación falló antes de publicar, el temporal propio se eliminó y la etapa es `intent`/`temporary_verified`; una caída no ejecuta esa limpieza y deja la intención pendiente bloqueando.
