# Folder Sync Lab — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Construir seis aplicaciones Windows funcionalmente equivalentes para sincronizar carpetas con progreso visible y protección contra pérdida de archivos.

**Architecture:** Seis motores independientes sujetos a escenarios compartidos. Separar reglas puras, acceso al sistema de archivos, persistencia/recuperación y presentación. Completar y validar Rust antes de replicar su comportamiento en los otros cinco lenguajes.

**Tech Stack:** Rust/Tauri/TypeScript, C#/.NET/WPF, Go/Wails/TypeScript, Python/PySide6, Ruby/GTK3 y Object Pascal/Delphi/VCL; SQLite por implementación; SHA-256 para contenido.

**Spec:** `../specs/2026-11-16-folder-sync-design.md` (leer completo antes de ejecutar).

**Estado (2026-12-31):** ejecución activa. Tareas 2–5 implementadas y 7 parcialmente en Rust: app de escritorio Windows con análisis, dashboard y copia verificada; 99 pruebas aprobadas. Tarea 6 parcial (journal y mutex listos, falta el reconciliador); tarea 8 (bidireccional) pendiente. Tareas 10 (Go), 11 (Python) y 12 (Ruby) parcialmente entregadas: motor unidireccional + CLI + SQLite + journal + bloqueo + pruebas (Python además UI PySide6 headless); UI Wails, UI GTK3, bidireccional y reconciliación siguen pendientes. Tareas 9 (C#) y 13 (Delphi) tienen plan escrito y están bloqueadas por toolchain ausente; tarea 14 pendiente. Consultar `../../progress.md` para evidencia, limitaciones y decisiones.

## Global Constraints

- Windows 11 x64 como objetivo inicial.
- Unidireccional por defecto y bidireccional habilitable.
- Sin propagación automática de eliminaciones en ninguna dirección.
- Conservar versiones anteriores al reemplazar contenido; no borrar primero el original.
- SHA-256 por streaming; no asumir igualdad por tamaño y fecha.
- No seguir enlaces simbólicos, junctions ni otros puntos de reanálisis.
- Una operación activa del laboratorio mediante mutex común entre las seis versiones.
- Copia, verificación, persistencia y recuperación fuera del hilo de interfaz.
- Pruebas con carpetas temporales; nunca operar sobre datos personales por defecto.
- No instalar software ni cambiar configuración global sin autorización.
- No declarar una versión terminada si solo hay código sin compilar o progreso simulado.
- No prometer durabilidad absoluta ante fallos físicos; aplicar el modelo de fallos del diseño.

## Review Focus

- Misma ruta mediante alias de volumen o junction: rechazar antes de escribir (tarea 3).
- Archivo que cambia entre análisis y publicación: conservar destino y reportar incidencia (tarea 5).
- Destino lleno al conservar una versión: mantener original y no marcar éxito (tarea 5).
- Caída después de publicar pero antes de actualizar SQLite: reconciliar sin duplicar ni perder versiones (tarea 6).
- Otra implementación con recuperación pendiente: bloquear, no apropiarse del registro privado (tarea 6).

## Organización y alcance del plan

Este archivo es el plan maestro y el plan de tareas para la referencia Rust. Para evitar mezclar seis toolchains en un único detalle inestable, las tareas 9–13 generan un plan específico de cada port después de estabilizar contratos y validar su entorno. Cada port debe entregar software completo y verificable; no solo scaffolding. Los seis forman parte del alcance aprobado.

Estructura prevista:

```text
docs/superpowers/specs/                 diseño aprobado
docs/superpowers/plans/                 este plan y planes de cada port
spec/scenarios/                        casos JSON independientes de lenguaje
spec/schemas/                          contratos JSON versionados
fixtures/                              generadores de datos, sin archivos personales
implementations/rust-tauri/
  src/                                 UI TypeScript
  src-tauri/src/                        puente Tauri
  crates/sync-core/src/                 reglas y ejecución
  crates/sync-core/tests/               pruebas del motor
implementations/csharp-wpf/
implementations/go-wails/
implementations/python-pyside/
implementations/ruby-gtk/
implementations/delphi-vcl/
```

## Protocolo de trabajo por tarea

Cada tarea funcional sigue este ciclo, sin saltar directamente a implementación:

- [ ] Escribir el test nombrado con sus aserciones descritas.
- [ ] Ejecutarlo y registrar el fallo esperado por comportamiento ausente, no por un entorno roto.
- [ ] Implementar la interfaz indicada con el mínimo necesario.
- [ ] Ejecutar la prueba y después la suite del componente; registrar resultados.
- [ ] Revisar seguridad y cambios ajenos; hacer commit acotado si ya existe un repositorio inicializado para este proyecto.

No ejecutar Git desde `C:\Users\isidr\projects`: no es un repositorio. Inicializar un repositorio propio al comenzar la ejecución si el usuario lo permite; no crear commits durante esta pausa documental.

## Tarea 1 — Validar entornos sin alterar el equipo

**Files:** crear `docs/toolchains.md`, `docs/windows-build-matrix.md`.
**Interfaces:** produce una matriz disponible/ausente/no verificado por herramienta y versión; no API de producto.

- [ ] Consultar versiones de Rust/Cargo, MSVC/Windows SDK, Node/npm, WebView2, .NET SDK, Go/Wails, Python/PySide6, Ruby/GTK y Delphi/compilador/licencia, sin mostrar secretos.
- [ ] Comparar requisitos de versiones estables de cada toolkit con su documentación oficial vigente; registrar URLs, fechas y versión elegida. Para web UI elegir TypeScript + React + Vite tanto en Tauri como en Wails, salvo incompatibilidad demostrada que se documentará antes de cambiar.
- [ ] Registrar comandos reproducibles por implementación y obstáculos de empaquetado, especialmente Ruby/GTK y Delphi. No descargar ni instalar automáticamente.
- [ ] Para cada entorno ausente, pedir autorización o marcarlo bloqueado; no fingir compilación. Un bloqueo de un port no cancela los demás.

**Verificación:** matriz completa de seis filas; cada herramienta clasificada con evidencia. Esta tarea es documental, sin ciclo RED/GREEN de código.

## Tarea 2 — Fijar contrato y primera regla de comparación

**Files:** crear `spec/schemas/scenario-v1.schema.json`, `spec/scenarios/unidirectional.json`, `spec/scenarios/bidirectional.json`, `fixtures/README.md`, `implementations/rust-tauri/Cargo.toml`, `implementations/rust-tauri/crates/sync-core/Cargo.toml`, `implementations/rust-tauri/crates/sync-core/src/{lib,model,planner}.rs`, `implementations/rust-tauri/crates/sync-core/tests/planner.rs`.

**Interfaces:** `plan(left: &Snapshot, right: &Snapshot, baseline: Option<&Baseline>, mode: SyncMode) -> SyncPlan`. Modelos serializables: `Entry { relative_path, kind, size_bytes, modified_time, sha256 }`, `Snapshot { entries, issues }`, `SyncMode::{OneWay,TwoWay}`, `Baseline`, `SyncPlan { operations, issues, transfer_bytes }`. Operaciones: crear directorio, copiar nuevo, reemplazar, sin cambios, conflicto y ausencia pendiente. Rutas JSON relativas con `/`; conversión a rutas Windows solo en el adaptador.

- [ ] RED: `one_way_retains_destination_only` verifica cero operaciones destructivas para archivos solo en B; `one_way_source_wins` verifica reemplazo de B incluso con fecha más reciente; `same_size_time_different_hash_is_changed` verifica cambio.
- [ ] Ejecutar desde `implementations/rust-tauri`: `cargo test -p sync-core --test planner`; esperar fallos por reglas ausentes.
- [ ] Implementar los tipos y reglas puras; fixtures declaran snapshots de entrada, base, modo y acciones esperadas, no dependen de rutas absolutas.
- [ ] GREEN: repetir comando; validar escenarios JSON contra el schema elegido en tarea 1. Un conjunto de escenarios debe servir a los seis ports.

## Tarea 3 — Explorar y validar carpetas Windows

**Files:** crear `crates/sync-core/src/{scanner,paths,volume}.rs` y `crates/sync-core/tests/scanner.rs` dentro de la implementación Rust.

**Interfaces:** `validate_pair(left: &Path, right: &Path) -> Result<ValidatedPair, SyncError>`; `scan(root: &ValidatedRoot, control: &RunControl) -> Result<Snapshot, SyncError>`; `volume_info(root: &ValidatedRoot) -> Result<VolumeInfo, SyncError>`. `RunControl` expone pausa/cancelación seguras entre hilos; `VolumeInfo` incluye identidad, total, libre y ocupado.

- [ ] RED: `reject_same_or_nested_root`, `reject_junction_alias`, `volume_identity_change_blocks`, `includes_empty_unicode_hidden`, `inaccessible_is_issue`, `hash_detects_equal_metadata_change`; comprobar rechazo sin escrituras y hashes correctos.
- [ ] Ejecutar `cargo test -p sync-core --test scanner`; diferenciar test Windows no disponible de test aprobado.
- [ ] Implementar normalización real, detección de puntos de reanálisis y lectura SHA-256 por bloques con comprobaciones antes/después. No entrar en áreas internas reservadas.
- [ ] GREEN: repetir y probar en carpetas temporales de NTFS. exFAT físico queda pendiente si no hay volumen de prueba autorizado.

## Tarea 4 — Persistir perfiles y estado base

**Files:** crear `crates/sync-core/src/store.rs`, `crates/sync-core/tests/store.rs`.

**Interfaces:** `Store::open(path: &Path) -> Result<Store, SyncError>`; `save_profile(&self, profile: &Profile)`; `load_baseline(&self, profile_id: &str) -> Result<Baseline, SyncError>`; `commit_verified(&self, run_id: &str, entries: &[VerifiedEntry]) -> Result<(), SyncError>`. `Profile` incluye raíces, identidades de volúmenes y modo; SQLite local por implementación.

- [ ] RED: `profile_roundtrip`, `new_profile_defaults_one_way`, `failed_entry_never_updates_baseline`, `schema_upgrade_preserves_profile`, `two_stores_do_not_share_mutable_database`.
- [ ] Ejecutar `cargo test -p sync-core --test store`; implementar migración inicial y transacciones únicamente para resultados verificados.
- [ ] GREEN: repetir y verificar rollback con error inyectado antes de commit. Conservar pruebas de compatibilidad al agregar migraciones.

## Tarea 5 — Copiar, verificar, pausar y cancelar sin destruir originales

**Files:** crear `crates/sync-core/src/{executor,progress,backup}.rs`, `crates/sync-core/tests/executor.rs`.

**Interfaces:** `execute(plan: &SyncPlan, store: &Store, control: &RunControl, emit: impl Fn(ProgressEvent)) -> Result<RunSummary, SyncError>`. `ProgressEvent` identifica ejecución, elemento, fase, bytes realizados/totales y estado; `RunSummary` separa completados, errores, conflictos y cancelación. Adaptadores inyectables de archivos y fallos para pruebas sin llenar discos reales.

- [ ] RED: `copy_hash_matches`, `replace_keeps_previous_version`, `source_changes_preserves_destination`, `destination_changes_blocks_replace`, `disk_full_keeps_original`, `pause_does_not_publish`, `cancel_keeps_committed_files`, `zero_bytes_completes_without_division`.
- [ ] Ejecutar `cargo test -p sync-core --test executor`; confirmar que reemplazos fallidos no modifican el original.
- [ ] Implementar temporal exclusivo, copia por bloques, verificación, revalidación y reemplazo Windows sin borrar primero el original. Reservar `.folder-sync-lab` solo al ejecutar, rechazar colisiones ajenas; retener versiones y medir su espacio.
- [ ] GREEN: repetir; comprobar una transferencia activa y memoria acotada con un archivo generado mayor que el buffer. No usar un archivo personal.

## Tarea 6 — Recuperación y exclusión entre las seis aplicaciones

**Files:** crear `crates/sync-core/src/{journal,lock,recovery}.rs`, `crates/sync-core/tests/recovery.rs`; crear `spec/schemas/recovery-marker-v1.schema.json`.

**Interfaces:** `acquire_lab_lock() -> Result<LabGuard, SyncError>`; `recover(profile: &Profile, store: &Store) -> Result<RecoveryReport, SyncError>`. Mutex común `Global\FolderSyncLab.Execution.v1`; permisos mínimos y fallo cerrado. Marker común contiene versión de schema, implementación propietaria y operación pendiente, sin secretos; registro detallado sigue siendo privado.

- [ ] RED: `second_process_is_blocked`, `crash_before_publish`, `crash_after_publish_before_database`, `disconnect_requires_recovery`, `foreign_owner_marker_blocks`, `unknown_temporary_is_not_deleted`.
- [ ] Ejecutar `cargo test -p sync-core --test recovery`; usar procesos auxiliares y fallos inyectados, no cortes físicos.
- [ ] Implementar registro previo durable y reconciliación; mantener artefactos ambiguos y pedir intervención. Aplicar bloqueo también al análisis y a recuperación.
- [ ] GREEN: repetir y verificar originales/versiones/hashes/base tras cada punto de fallo. No declarar durabilidad absoluta ante pérdida de energía.

## Tarea 7 — Dashboard Tauri funcional

**Files:** crear `src-tauri/{Cargo.toml,tauri.conf.json}`, `src-tauri/src/{main,commands}.rs`, `src-tauri/capabilities/default.json`, `src/{App.tsx,styles.css,bridge.ts,types.ts}`, `src/components/{FolderPair,VolumeSummary,RunProgress,FileList,RunHistory}.tsx`, `src/tests/dashboard.test.tsx` y configuración React/Vite dentro de Rust.

**Interfaces:** comandos `analyze(profile_id) -> plan_id`, `start(plan_id) -> run_id`, `pause(run_id)`, `resume(run_id)`, `cancel(run_id)`, `resolve_conflict(plan_id, relative_path, choice)`; evento `sync-progress` con contrato `ProgressEvent`. Persistir perfiles mediante comandos tipados, nunca shell genérico.

- [ ] Antes de implementar, presentar boceto del dashboard minimalista para revisión; no convertir la especificación funcional en un diseño visual no revisado.
- [ ] RED: tests de UI `analysis_has_no_fake_percentage`, `bytes_and_count_are_separate`, `errors_visible_without_color`, `stale_run_event_ignored`, `cancel_is_not_rollback`, `large_list_is_paginated`, `pause_disables_invalid_actions` con puente simulado.
- [ ] Ejecutar `npm test -- --run`; implementar puente asíncrono con bloqueo fuera del hilo UI, selección nativa de carpetas, lista paginada, resumen de unidades y controles accesibles. Limitar emisión de eventos a 10 Hz como máximo sin omitir estado final.
- [ ] GREEN: repetir; `cargo test --workspace` y `npm run build`. Ejecutar manualmente el escritorio con copia real entre carpetas de prueba, verificar progreso individual/general, teclado, escalado 100/150 %, errores, pausa/cancelación y resumen final.
- [ ] Validar primera entrega unidireccional; no anunciar bidireccional hasta tarea 8.

## Tarea 8 — Completar bidireccional e historial

**Files:** modificar `planner.rs`, `store.rs`, `commands.rs`, `FileList.tsx`, `RunHistory.tsx`; crear `crates/sync-core/tests/bidirectional.rs`, `src/tests/conflicts.test.tsx`.

**Interfaces:** ampliar `plan` existente, sin cambiar semántica unidireccional; `choice` admite `UseLeft`, `UseRight`, `Ignore`, `RestorePresent`. Actualizar base solo tras igualdad verificada.

- [ ] RED: `first_run_different_is_conflict`, `one_side_changed_propagates`, `both_same_change_no_copy`, `both_different_unchanged_until_choice`, `one_side_deleted_is_pending`, `both_deleted_record_absence`, `rename_never_implies_delete`, `ignored_conflict_keeps_baseline`, `resolution_preserves_losing_version`.
- [ ] Ejecutar `cargo test -p sync-core --test bidirectional`; añadir pruebas UI de elección explícita y revalidación del plan tras una resolución.
- [ ] Implementar reglas del diseño, consulta de historial, errores por ruta, consumo de versiones retenidas y apertura segura de su ubicación.
- [ ] GREEN: ejecutar `cargo test --workspace`, `npm test -- --run`, `npm run build`; comprobar manualmente dos ejecuciones sucesivas y reinicio de la aplicación. Registrar matriz de aceptación y limitaciones físicas pendientes.

## Tareas 9–13 — Implementar las otras cinco versiones

Cada tarea produce primero su plan detallado de port con el mismo formato RED/GREEN, rutas exactas y firmas idiomáticas, basado en los contratos ya estabilizados. Después entrega una aplicación autónoma. No ejecutar los cinco ports de forma simultánea antes de cerrar la referencia.

| Tarea | Plan a crear en `docs/superpowers/plans/` | Raíz y estructura previstas | Pruebas y compilación |
| --- | --- | --- | --- |
| 9 — C# | `csharp-wpf-implementation-plan.md` | `implementations/csharp-wpf/src/{Sync.Core,Sync.Windows,Sync.Desktop}/`, `tests/Sync.Tests/` | xUnit: `dotnet test`; `dotnet publish` para `win-x64` autocontenido |
| 10 — Go | `go-wails-implementation-plan.md` | `implementations/go-wails/internal/{model,planner,scanner,store,executor,recovery}/`, `frontend/src/` | `go test ./...`; pruebas frontend; comando Wails de versión validada en tarea 1 |
| 11 — Python | `python-pyside-implementation-plan.md` | `implementations/python-pyside/src/folder_sync/{core,windows,ui}/`, `tests/` | `python -m pytest`; empaquetado PyInstaller con Qt verificado |
| 12 — Ruby | `ruby-gtk-implementation-plan.md` | `implementations/ruby-gtk/lib/folder_sync/{core,windows,ui}/`, `test/` | Minitest vía `bundle exec rake test`; distribución GTK validada en Windows |
| 13 — Delphi | `delphi-vcl-implementation-plan.md` | `implementations/delphi-vcl/src/{Core,Windows,UI}/`, `tests/` | DUnitX y build Win64 con toolchain Delphi licenciado disponible |

**Interfaces comunes consumidas:** schema de escenarios, reglas `plan`, snapshots, acciones, eventos, marcador de recuperación y mutex. Cada port produce sus adaptadores de disco, persistencia, copia segura y UI; no invoca el motor Rust.

Para cada fila:

- [ ] Escribir el plan específico y fijar dependencias/comandos exactos compatibles con el entorno comprobado; no inventar una prueba ejecutada si no hay compilador.
- [ ] RED: cargar los escenarios compartidos y comparar acciones/estados; probar los cinco riesgos de Review Focus y todos los casos de las tareas 2–8 con herramientas nativas.
- [ ] GREEN incremental: implementar modelos/planificador, disco, SQLite, copia/verificación, recuperación/bloqueo, dashboard y bidireccional; revisar cada unidad antes de la siguiente.
- [ ] Ejecutar suite completa, build y prueba manual de escritorio con archivos reales de prueba. Confirmar progreso, espacio, pausas, conflictos y recuperación, no solo apertura de ventana.
- [ ] Documentar distribución, limitaciones, versiones y matriz de aceptación. Si falta un toolchain, dejar explícitamente «compilación no verificada», no «terminado».

## Tarea 14 — Distribución y comparación final

**Files:** crear `README.md`, `docs/user-guide.md`, `docs/acceptance-matrix.md`, `docs/benchmarks.md` y scripts de datos sintéticos en `fixtures/`.
**Interfaces:** cada aplicación recibe el mismo conjunto de archivos por selección de carpetas; exporta o documenta un resumen comparable de ejecución sin rutas privadas publicadas.

- [ ] Ejecutar por separado las seis suites y builds de distribución; registrar comandos, versiones y resultados.
- [ ] Probar instalación/arranque sin entorno de desarrollo cuando exista un entorno limpio disponible; de lo contrario marcarlo pendiente. No prometer firma de instaladores sin certificado.
- [ ] Comparar con hashes y política iguales: muchos archivos pequeños, pocos grandes y cambios parciales entre ejecuciones; registrar hardware, caché fría/caliente, tiempos de análisis/copia/verificación, CPU, memoria y respuesta UI.
- [ ] Confirmar que los hashes esperados y versiones retenidas coinciden y que ninguna ejecución propaga borrados.
- [ ] Documentar uso, recuperación, ubicación de SQLite/versiones, consumo de espacio y límites. Revisión final independiente antes de declarar paridad.

## Comprobación de cobertura del plan

- Diseño §§1–3: seis implementaciones y alcance → tareas 1, 7–14.
- Diseño §§4–6: validación, comparación, seguridad y fallos → tareas 2–6, 8.
- Diseño §7: dashboard y progreso → tarea 7 y paridad 9–13.
- Diseño §8: aislamiento y persistencia → tareas 2, 4, 6.
- Diseño §§9–10: pruebas, distribución y decisiones técnicas → tareas 1, 9–14.
- No se han ejecutado estas tareas. Las casillas vacías son intencionales.

## Retomar posteriormente

Leer este archivo y el diseño enlazado. Comprobar cambios del usuario antes de editar. Confirmar que desea iniciar y elegir ejecución nativa o por subagentes; se recomienda revisión independiente por tarea debido al riesgo de sobrescritura. Comenzar en tarea 1, no instalar herramientas anticipadamente ni tratar este documento como autorización para operar sobre sus discos.
