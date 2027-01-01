# Delphi + VCL — Plan de implementación del port

**Tarea del plan maestro:** 13 — Delphi.
**Estado:** **BLOQUEADO — sin compilación ni pruebas ejecutadas.** El 2026-12-31 no existen `dcc64`, `dcc32`, `bds`, `msbuild` ni una instalación de RAD Studio/Embarcadero en las ubicaciones comprobadas. RAD Studio y Delphi son comerciales y requieren licencia; no hay compilador disponible en este equipo. No existe código de producto de este port; este documento es el plan exigido antes de implementarlo.

**Objetivo:** aplicación Windows autónoma funcionalmente equivalente a la referencia Rust, sin invocar su motor, cumpliendo el diseño `../specs/2026-11-16-folder-sync-design.md`.

**Stack previsto:** Object Pascal, RAD Studio 13.2 o superior, VCL Win64, SQLite mediante FireDAC (o enlace directo a `sqlite3.dll` fijado en el proyecto) y DUnitX para pruebas.

## Requisitos y verificación previa

| Requisito | Comprobado el 2026-12-31 |
| --- | --- |
| RAD Studio / Delphi 13.2 | Ausente; sin `dcc64`, `dcc32`, `bds` ni `msbuild` |
| Licencia | No disponible / no verificada |
| DUnitX | Se distribuye con RAD Studio; no verificable sin instalación |
| SQLite | FireDAC SQLite (incluido en RAD Studio) o `sqlite3.dll` propio; decisión a fijar al validar el entorno |

Comandos previstos (no ejecutados):

```powershell
# Desde la consola de RAD Studio o con msbuild disponible
msbuild implementations\delphi-vcl\FolderSyncLab.dproj /p:Configuration=Release /p:Platform=Win64
implementations\delphi-vcl\bin\Win64\Release\FolderSyncLab.exe
implementations\delphi-vcl\bin\Win64\Release\FolderSyncLab.Tests.exe
```

## Estructura y arquitectura

```text
implementations/delphi-vcl/
├── FolderSyncLab.groupproj
├── src/
│   ├── Core/               modelos, reglas puras, planificador (sin VCL)
│   ├── Windows/            rutas reales, reparse points, volumen, mutex Win32, reemplazo seguro
│   ├── Storage/            SQLite: perfiles, runs, baseline, journal y migraciones
│   ├── Execution/          escáner, copia por bloques, verificación, versiones, recuperación
│   └── UI/                 VCL: formulario principal, acciones y presentador
└── tests/                  DUnitX: contrato, planner, scanner, storage, executor, recovery
```

Reglas de dependencia: `Core` no usa VCL ni disco; `UI` solo presenta datos y traduce acciones a comandos tipados; el motor se ejecuta en un hilo de trabajo y publica eventos de progreso limitados a 10 Hz sin omitir el estado final; la lógica de sobrescritura vive en `Execution`.

Interfaces idiomáticas previstas:

- `Plan(const Left, Right: TSnapshot; const Baseline: TBaseline; const Mode: TSyncMode): TSyncPlan`
- `ValidatePair(const Left, Right: string): TValidatedPair`
- `Scan(const Root: TValidatedRoot; const Control: TRunControl): TSnapshot`
- `TStore.Open(const Path: string)`, `SaveProfile`, `LoadBaseline`, `BeginRun`, `CommitVerified`, `FinalizeIntent`
- `Execute(const Context: TExecution; const Control: TRunControl; const Emit: TProgressProc): TRunSummary`
- `AcquireLabLock: TLabGuard` con mutex `Global\FolderSyncLab.Execution.v1`

## Tareas RED/GREEN

- [ ] **T13.1 Contrato y proyecto:** grupos de proyectos, `FolderSyncLab.dproj` Win64, pruebas DUnitX que leen `spec/schemas/scenario-v1.schema.json` y escenarios compartidos; RED por unidades ausentes.
- [ ] **T13.2 Planificador:** `one_way_retains_destination_only`, `one_way_source_wins`, `same_size_time_different_hash_is_changed`, `empty_directory_is_created`, conflictos archivo/directorio, rutas reservadas, `issues` bloquean escrituras y `TwoWay` bloqueado hasta T13.8. Comparar operaciones, direcciones y bytes literales.
- [ ] **T13.3 Escáner y volumen:** `reject_same_or_nested_root`, `reject_junction_alias`, `includes_empty_unicode_hidden`, `inaccessible_is_issue`, `hash_detects_equal_metadata_change`; SHA-256 por streaming con WinCrypt/BCrypt, atributos `FILE_ATTRIBUTE_REPARSE_POINT`, `GetFinalPathNameByHandleW` y `GetDiskFreeSpaceExW`.
- [ ] **T13.4 Persistencia:** `profile_roundtrip`, `new_profile_defaults_one_way`, `failed_entry_never_updates_baseline`, `schema_upgrade_preserves_profile`, rollback con fallo inyectado; SQLite con transacciones inmediatas y `application_id` propio.
- [ ] **T13.5 Ejecutor:** `copy_hash_matches`, `replace_keeps_previous_version`, `source_changes_preserves_destination`, `destination_changes_blocks_replace`, `disk_full_keeps_original`, `pause_does_not_publish`, `cancel_keeps_committed_files`, `zero_bytes_completes_without_division`; temporal exclusivo en el mismo volumen, flush, reemplazo con `ReplaceFileW`/`MoveFileExW` sin borrar primero el original, versiones en `.folder-sync-lab\versions` y marcador de propiedad.
- [ ] **T13.6 Bloqueo y recuperación:** `second_process_is_blocked`, `crash_before_publish`, `crash_after_publish_before_database`, `disconnect_requires_recovery`, `foreign_owner_marker_blocks`, `unknown_temporary_is_not_deleted`; `CreateMutexW` global y journal durable previo a publicar.
- [ ] **T13.7 Dashboard VCL:** `analysis_has_no_fake_percentage`, `bytes_and_count_are_separate`, `errors_visible_without_color`, `stale_run_event_ignored`, `cancel_is_not_rollback`, `large_list_is_paginated`, `pause_disables_invalid_actions`; formulario principal con resumen de unidades, lista paginada, selección de carpetas y controles accesibles.
- [ ] **T13.8 Bidireccional e historial:** `first_run_different_is_conflict`, `one_side_changed_propagates`, `both_same_change_no_copy`, `both_different_unchanged_until_choice`, `one_side_deleted_is_pending`, `both_deleted_record_absence`, `rename_never_implies_delete`, `ignored_conflict_keeps_baseline`, `resolution_preserves_losing_version`.
- [ ] **T13.9 Distribución y aceptación:** compilar Win64 Release con `msbuild`/`dcc64`, ejecutar `FolderSyncLab.Tests.exe`, prueba manual con carpetas temporales y matriz de aceptación. No prometer instalador ni firma sin certificado.

## Review Focus

- Alias de volumen/junction: rechazar con rutas reales y handles, no comparando prefijos de texto.
- Origen cambiado entre análisis y publicación: conservar destino y reportar incidencia.
- Disco lleno al conservar versión: mantener original y no marcar éxito.
- Caída después de publicar y antes de SQLite: reconciliar journal sin duplicar ni perder versiones.
- Registro pendiente de otra implementación: bloquear sin apropiarse del área interna ajena.

## Criterio de salida

No se declarará terminado hasta compilar con RAD Studio/Delphi 13.2 Win64, ejecutar DUnitX y superar la prueba manual del escritorio. Hasta entonces este port permanece **planificado / bloqueado por toolchain y licencia**.
