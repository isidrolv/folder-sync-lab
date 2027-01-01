# C# + WPF — Plan de implementación del port

**Tarea del plan maestro:** 9 — C#.
**Estado:** **BLOQUEADO — sin compilación ni pruebas ejecutadas.** El 2026-12-31 no hay `dotnet` en PATH, ni SDK en `C:\Program Files\dotnet`, ni MSBuild disponible en este equipo. No existe código de producto de este port; este documento es el plan exigido antes de implementarlo.

**Objetivo:** aplicación Windows autónoma funcionalmente equivalente a la referencia Rust, sin invocar su motor, cumpliendo el diseño `../specs/2026-11-16-folder-sync-design.md`.

**Stack previsto:** .NET 10 (LTS) / C# 14, WPF (`net10.0-windows`, `<UseWPF>true</UseWPF>`), SQLite mediante `Microsoft.Data.Sqlite`, xUnit para pruebas y publicación autocontenida `win-x64`.

## Requisitos y verificación previa

| Requisito | Comprobado el 2026-12-31 |
| --- | --- |
| .NET SDK 10 | Ausente: `dotnet` no está en PATH ni en `C:\Program Files\dotnet` |
| Carga de escritorio Windows / WPF | No verificable sin SDK |
| WebView2 | No aplica (WPF nativo) |
| SQLite | Se resolverá con paquete NuGet `Microsoft.Data.Sqlite` (versión fijada en `Directory.Packages.props`) |

Comandos previstos (no ejecutados):

```powershell
cd implementations/csharp-wpf
dotnet restore
dotnet test
dotnet build -c Release
dotnet publish src/Sync.Desktop -c Release -r win-x64 --self-contained true
```

## Estructura y arquitectura

```text
implementations/csharp-wpf/
├── FolderSyncLab.sln
├── Directory.Packages.props
├── src/
│   ├── Sync.Core/          modelos, reglas puras, planificador, contratos de escenarios
│   ├── Sync.Windows/       rutas reales, reparse points, volumen, mutex Win32, reemplazo seguro
│   ├── Sync.Storage/       SQLite: perfiles, runs, baseline, journal y migraciones
│   ├── Sync.Execution/     escáner, copia por bloques, verificación, versiones, recuperación
│   └── Sync.Desktop/       WPF + MVVM, comandos tipados, progreso por eventos
└── tests/
    └── Sync.Tests/         xUnit: contrato, planner, scanner, store, executor, recovery, UI
```

Separación estricta: `Sync.Core` no hace E/S; `Sync.Desktop` no decide sobrescrituras; el motor se ejecuta fuera del hilo de UI con `CancellationToken` y `IProgress<ProgressEvent>`; los eventos se limitan a 10 Hz sin omitir el estado final.

Interfaces idiomáticas previstas:

- `SyncPlan Planner.Plan(Snapshot left, Snapshot right, Baseline? baseline, SyncMode mode)`
- `ValidatedPair PathValidator.ValidatePair(string left, string right)`
- `Snapshot Scanner.Scan(ValidatedRoot root, RunControl control)`
- `Store.Open(string path)`, `SaveProfile`, `LoadBaseline`, `BeginRun`, `CommitVerified`, `FinalizeIntent`
- `RunSummary Executor.Execute(Execution context, RunControl control, Action<ProgressEvent> emit)`
- `LabGuard LabLock.Acquire()` con mutex `Global\FolderSyncLab.Execution.v1`

## Tareas RED/GREEN

- [ ] **T9.1 Contrato y solución:** crear solución, proyectos, `Directory.Packages.props`; pruebas que cargan `spec/schemas/scenario-v1.schema.json` y `spec/scenarios/unidirectional.json`; RED por tipos ausentes.
- [ ] **T9.2 Planificador:** `one_way_retains_destination_only`, `one_way_source_wins`, `same_size_time_different_hash_is_changed`, `empty_directory_is_created`, conflictos archivo/directorio, rutas reservadas, `issues` bloquean escrituras y `TwoWay` bloqueado hasta T9.8. Comparar operaciones, direcciones y bytes literales contra los escenarios activos.
- [ ] **T9.3 Escáner y volumen:** `reject_same_or_nested_root`, `reject_junction_alias`, `includes_empty_unicode_hidden`, `inaccessible_is_issue`, `hash_detects_equal_metadata_change`, `modified_time_preserves_ntfs_fraction`; SHA-256 por streaming con `IncrementalHash`, `FileAttributes.ReparsePoint` + `GetFinalPathNameByHandleW`, `GetDiskFreeSpaceExW`.
- [ ] **T9.4 Persistencia:** `profile_roundtrip`, `new_profile_defaults_one_way`, `failed_entry_never_updates_baseline`, `schema_upgrade_preserves_profile`, rollback con fallo inyectado; SQLite con `application_id` propio y transacciones inmediatas.
- [ ] **T9.5 Ejecutor:** `copy_hash_matches`, `replace_keeps_previous_version`, `source_changes_preserves_destination`, `destination_changes_blocks_replace`, `disk_full_keeps_original`, `pause_does_not_publish`, `cancel_keeps_committed_files`, `zero_bytes_completes_without_division`; temporal exclusivo en el mismo volumen, `Flush(true)`, reemplazo con `ReplaceFileW`/`MoveFileExW` sin borrar primero el original, versiones en `.folder-sync-lab/versions` y marcador de propiedad.
- [ ] **T9.6 Bloqueo y recuperación:** `second_process_is_blocked`, `crash_before_publish`, `crash_after_publish_before_database`, `disconnect_requires_recovery`, `foreign_owner_marker_blocks`, `unknown_temporary_is_not_deleted`; `Mutex` Win32 con nombre global y journal SQLite previo a publicar.
- [ ] **T9.7 Dashboard WPF:** `analysis_has_no_fake_percentage`, `bytes_and_count_are_separate`, `errors_visible_without_color`, `stale_run_event_ignored`, `cancel_is_not_rollback`, `large_list_is_paginated`, `pause_disables_invalid_actions`; MVVM con puente simulado en pruebas, selección nativa de carpetas y accesibilidad por teclado.
- [ ] **T9.8 Bidireccional e historial:** `first_run_different_is_conflict`, `one_side_changed_propagates`, `both_same_change_no_copy`, `both_different_unchanged_until_choice`, `one_side_deleted_is_pending`, `both_deleted_record_absence`, `rename_never_implies_delete`, `ignored_conflict_keeps_baseline`, `resolution_preserves_losing_version`.
- [ ] **T9.9 Distribución y aceptación:** `dotnet test` completo, `dotnet publish -c Release -r win-x64 --self-contained true`, prueba manual con carpetas temporales (análisis, copia, reemplazo con versión, pausa/cancelación, reinicio) y matriz de aceptación.

## Review Focus

- Alias de volumen/junction: rechazar con rutas reales y handles, no comparando prefijos de texto.
- Origen cambiado entre análisis y publicación: conservar destino y reportar incidencia.
- Disco lleno al conservar versión: mantener original y no marcar éxito.
- Caída después de publicar y antes de SQLite: reconciliar journal sin duplicar ni perder versiones.
- Registro pendiente de otra implementación: bloquear sin apropiarse del área interna ajena.

## Criterio de salida

No se declarará terminado hasta que `dotnet test` y `dotnet publish` se ejecuten de verdad en un equipo con .NET SDK 10 y la prueba manual del escritorio pase. Hasta entonces este port permanece **planificado / bloqueado por toolchain**.
