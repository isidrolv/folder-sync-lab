# Go + Wails — Plan de implementación del port

**Tarea del plan maestro:** 10 — Go.
**Estado a 2026-12-31:** **parcial verificado — motor + CLI unidireccional implementados, compilados y probados; UI Wails, bidireccional y reconciliación automática NO implementados.** El binario `implementations/go-wails/bin/folder-sync-lab.exe` compila y la suite `go test ./...` pasa. `wails3` no está instalado en este equipo; no se instaló ni se generó frontend. No se declara terminada la aplicación de escritorio.

**Objetivo:** port autónomo en Go del diseño `../specs/2026-11-16-folder-sync-design.md`, consumiendo los escenarios JSON compartidos y sin invocar el motor Rust. Esta entrega cubre el motor seguro unidireccional A → B, persistencia SQLite local, bloqueo entre procesos y CLI; la capa Wails/TypeScript queda bloqueada por toolchain y fuera de lo verificado.

**Stack y versiones elegidas:** Go 1.26 (`go.mod` con `go 1.26.0`; toolchain comprobada `go1.26.5 windows/amd64`), `golang.org/x/sys v0.51.0` para Win32, `modernc.org/sqlite v1.64.0` (SQLite real en Go puro, sin CGO), CLI estándar en `cmd/folder-sync-lab`. Frontend previsto para una fase posterior: Wails v3.1.0 + TypeScript + React + Vite (aún no creado).

## Requisitos y verificación previa

| Requisito | Comprobado el 2026-12-31 |
| --- | --- |
| Go 1.26 | Disponible: `go version go1.26.5 windows/amd64` |
| Wails CLI `wails3` | Ausente en PATH; no se instaló en `.tools/` (entrega bloqueada en UI) |
| SQLite | Resuelto con `modernc.org/sqlite v1.64.0` descargado a la caché local de Go; SQLite real verificado por pruebas |
| Win32 / NTFS local | Disponible en Windows 11 x64; escáner, volumen, junction y mutex probados en `t.TempDir()` NTFS |
| exFAT físico, desconexión, corte de energía | No disponibles / no verificados |

Comandos ejecutados (desde `implementations/go-wails`):

```powershell
go test ./... -count=1
go vet ./...
go build -o bin/folder-sync-lab.exe ./cmd/folder-sync-lab
.\bin\folder-sync-lab.exe --help
.\bin\folder-sync-lab.exe --version
.\bin\folder-sync-lab.exe analyze <left> <right> [--json]
.\bin\folder-sync-lab.exe sync <left> <right> [--db <archivo>]
```

Comandos previstos para la UI cuando exista toolchain autorizado (no ejecutados):

```powershell
# GOBIN temporal bajo implementations/go-wails/.tools (no versionado)
go install github.com/wailsapp/wails/v3/cmd/wails3@v3.1.0
wails3 build
npm test -- --run
```

## Estructura y arquitectura

```text
implementations/go-wails/
├── go.mod, go.sum, README.md
├── bin/folder-sync-lab.exe          (generado, ignorado por .gitignore raíz)
├── cmd/folder-sync-lab/main.go      CLI + main_test.go
└── internal/
    ├── syncerr/                     errores tipados
    ├── model/                       contratos JSON + validador scenario-v1
    ├── planner/                     reglas puras + tests de escenarios compartidos
    ├── control/                     RunControl (pausa/cancelación cooperativa)
    ├── winfs/                       Win32: CreateFile/ReadFile/SetFileTime/handles
    ├── volume/                      identidad GUID+serial, NTFS/exFAT, espacio
    ├── paths/                       ValidatedPair, componentes reales, reparse points
    ├── scanner/                     Scan con SHA-256 streaming
    ├── backup/                      .folder-sync-lab, owner.json, versions
    ├── publish/                     MoveFileExW atómico
    ├── stream/                      copia por bloques + verificación del temporal
    ├── store/                       SQLite: profiles, runs, baseline, journal
    ├── executor/                    Execute seguro + revalidación + journal
    ├── lock/                        mutex Global\FolderSyncLab.Execution.v1
    └── engine/                      Analyze() y Sync() para la CLI
```

Separación estricta: `model`/`planner` no hacen E/S; `scanner` solo lee; `store` solo persiste; `executor` decide y ejecuta copias; `cmd` no decide qué sobrescribir. El motor no invoca Rust ni comparte su base de datos (`application_id` Go `1179864131` frente al Rust `1179864130`).

Interfaces idiomáticas implementadas:

- `planner.Plan(left, right model.Snapshot, baseline *model.Baseline, mode model.SyncMode) model.SyncPlan`
- `model.ParseSuite(data []byte) (*model.Suite, error)` + `model.ValidateSuiteJSON(data []byte) error`
- `paths.ValidatePair(left, right string) (paths.ValidatedPair, error)`; `ValidatedRoot.VerifyIdentity(expected string) error`
- `volume.ForPath(path string) (volume.Info, error)`
- `scanner.Scan(root *paths.ValidatedRoot, ctrl *control.RunControl) (model.Snapshot, error)`
- `store.Open(path string) (*Store, error)`; `SaveProfile`, `LoadProfile`, `BeginRun`, `LoadBaseline`, `CommitVerified`, `RecordIntent`, `AdvanceIntent`, `PendingIntents`, `FinalizeIntent`, `AbandonIntent`
- `executor.Execute(ex executor.Execution) (executor.RunSummary, error)` con `ExpectedLeft`/`ExpectedRight`
- `lock.Acquire() (*lock.Guard, error)`; `AcquireWaiting(timeout)`; `Guard.Release()`; `Guard.WasAbandoned()`
- `engine.Analyze(left, right, ctrl)`; `engine.Sync(engine.SyncOptions)`

## Tareas RED/GREEN

- [x] **T10.1 Contrato y módulo:** `go.mod` propio (`folder-sync-lab/go-wails`, Go 1.26), estructura `internal/...`, CLI base. Pruebas `TestSharedScenariosValidateAndMatchActiveCases`, `TestScenarioValidatorRejectsStructuralViolations`, `TestScenarioValidatorAcceptsPreciseFractionAndRejectsOutOfRange`, `TestScenarioValidatorAcceptsValidNullHashesAndBaselines` cargan `spec/scenarios/{unidirectional,bidirectional}.json` y validan el contrato `scenario-v1` (incluidas mutaciones inválidas). RED inicial: `go build ./...` falló por paquetes/tipos inexistentes antes de implementar; GREEN: pruebas de planner/modelo en verde.
- [x] **T10.2 Planificador:** 26 pruebas de reglas en `planner_test.go`: `TestOneWayRetainsDestinationOnly`, `TestOneWaySourceWins`, `TestSameSizeTimeDifferentHashIsChanged`, `TestIdenticalContentUnchangedDespiteTimestamp`, `TestNewFileCountsBytes`, `TestEmptyDirectoryIsCreated`, `TestDirectoryDirectoryIsUnchanged`, `TestFileDirectoryCollisionIsConflict`, `TestUnsafeOrReservedPathsBlockPlan`, `TestCaseCollisionWithinSnapshotBlocksPlan`, `TestWindowsCaseMatchIsNotASecondFile`, `TestInvalidTimestampFractionBlocksPlan`, `TestMissingHashBlocksPlan`, `TestDirectoryMetadataMustBeEmpty`, `TestScannerIssueBlocksWrites`, `TestUnfinishedTwoWayNeverFallsBackToOneWay`, `TestConflictingParentNeverPlansChildWrite`, `TestImplicitSourceDirectoryConflictsWithDestinationFile`, `TestSourceFileConflictsWithImplicitDestinationDirectory`, `TestInconsistentSnapshotBlocksWrites`, `TestByteTotalOverflowBlocksWrites`, `TestOperationsAreOrderedCaseInsensitivelyAndDirectoryBeforeChild`, `TestValidPathAcceptReject`, `TestValidTemporaryPath`, `TestPlanOutputValidatesAgainstScenarioSchema`, `TestEmptyPlanSerializesArraysNotNull`; más 4 pruebas de contrato/escenarios en `scenarios_test.go` (30 en el paquete `internal/planner`). Los 3 escenarios activos coinciden literalmente; los 2 `planned` bidireccionales se omiten y se verifica que quedan bloqueados con issue explícito. RED observado durante el desarrollo: `TestValidPathAcceptReject` falló al asumir `"..."` como ruta válida (la regla correcta la rechaza por punto final); corregida la expectativa. GREEN: `go test ./internal/planner` ok.
- [x] **T10.3 Escáner, rutas y volumen:** `TestRejectSameOrNestedRoot`, `TestRejectJunctionAlias`, `TestVolumeIdentityChangeBlocks`, `TestIncludesEmptyUnicodeHidden`, `TestInaccessibleIsIssue`, `TestHashDetectsEqualMetadataChange`, `TestInternalNameCollisionIsReportedWithoutWrites`, `TestOwnedInternalAreaIsSkipped`, `TestNestedJunctionIsNotFollowed`, `TestInternalNameBelowRootIsUserData`, `TestModifiedTimePreservesNtfsFraction`, `TestCancelledScanStopsWithoutWrites`; en `paths`: `TestVerifyComponentsRejectsNonLocalDrivePaths`, `TestVerifyComponentsRejectsJunctionInAncestors`, `TestInspectWithinRoot`, `TestValidatePairRejectsEmptyInput`, `TestValidatePairReturnsCanonicalRealPaths`. RED/CORRECCIÓN: `TestInternalNameBelowRootIsUserData` esperaba una sola operación y el planificador correctamente emitía también `create_directory` para los directorios implícitos; ajustada la aserción. `go test ./internal/scanner ./internal/paths` ok. exFAT físico queda pendiente.
- [x] **T10.4 Persistencia SQLite (23 pruebas):** `TestProfileRoundtrip`, `TestNewProfileDefaultsOneWay`, `TestFailedEntryNeverUpdatesBaseline`, `TestCommitVerifiedIsScopedToRunProfile`, `TestSchemaUpgradePreservesProfile` (v1→v3), `TestMigrationFromV2RetainsProfileAndExistingRun` (v2→v3), `TestTwoStoresDoNotShareDatabase`, `TestTransactionFailureRollsBackAllEntries` (trigger de fallo inyectado), `TestProfileChangeInvalidatesOldRunAndBaseline`, `TestFutureOrForeignSchemaIsNotAdopted` (incluye base con `application_id` de Rust), `TestUnverifiedOrUnsafeEntryIsRejected`, `TestVerifiedAbsenceIsSavedWithoutFileOperations`, `TestBaselineRoundtripAcrossReopen`, y pruebas de journal: `TestIntentSurvivesRestartBeforeAnyWrite`, `TestStageTransitionsAreOrderedAndDurable`, `TestProfileCannotChangeWhileRecoveryIsPending`, `TestOnlyOnePendingIntentPerProfilePreventsOverlap`, `TestPendingAndStaleRunsCannotChangeBaseline`, `TestStaleRunCannotChangeBaselineEvenWithoutPendingJournal`, `TestStaleRunCannotStartJournalOperation`, `TestFailedFinalizationKeepsPendingRecordAndOldBaseline`, `TestInvalidOrDuplicateIntentsAreRejected`, `TestAbandonIntentOnlyBeforePublish`. `go test ./internal/store` ok.
- [x] **T10.5 Ejecutor seguro (22 pruebas en `executor` + 7 en `backup`):** `TestCopiesNewFileAndVerifiesDestination`, `TestReplaceKeepsPreviousVersion`, `TestSequentialReplacesRetainEveryPreviousVersion`, `TestDestinationOnlyFilesAreNeverDeleted`, `TestChangedSourceKeepsDestinationUntouched` (cambio de igual tamaño), `TestChangedSourcePreservesExistingDestination`, `TestDestinationChangesBlocksReplace`, `TestDestinationAppearingBlocksCopyNew`, `TestForeignInternalFolderBlocksCleanPlanExecution`, `TestForeignInternalFolderIsReportedByScannerAndBlocksSync`, `TestPlanWithIssuesCopiesNothing`, `TestEmptyDirectoryIsCreated`, `TestNestedDirectoriesAndFilesAreCopied`, `TestZeroBytesCompletesWithoutDivision`, `TestCancellationKeepsAlreadyPublishedFiles`, `TestPauseDoesNotPublishUntilResume` (archivo de 3 MiB > búfer), `TestRetainFailureKeepsOriginalAndAbandonsIntent` (análogo a disco lleno al retener), `TestSourceLockedAtExecutionFailsWithoutTouchingDestination`, `TestCreateDirectoryDestinationChangedBlocks`, `TestModificationTimeIsPreserved`, `TestSecondRunReportsNoChanges`, `TestUnsupportedPlanDirectionIsRejected`; en `backup`: `TestOpenCreatesOwnedArea`, `TestOpenRejectsForeignDirectory`, `TestOpenRejectsWrongMarker`, `TestOpenRejectsReparseInternalArea`, `TestRetainCopiesContentAndUsedBytes`, `TestRetainPreservesRelativeFolders`, `TestRetainRejectsUnsafePath`. RED real durante el desarrollo: el ejecutor trataba claves ausentes en `ExpectedRight` como error y falló `TestCopiesNewFileAndVerifiesDestination` entre otros (8 fallos); corregido para interpretar ausencia en el snapshot como "no existía en el análisis". `go test ./internal/executor ./internal/backup` ok.
- [x] **T10.6 Bloqueo y journal:** `TestMutexNameIsTheSharedContract`, `TestCrossProcessExclusionReleaseAndAbandonedState` (procesos hijo con `-test.run=^TestLockChildProbe$`: bloqueado mientras el padre lo tiene, adquiere tras liberar, estado abandonado tras salir el propietario sin liberar), `TestAcquireWaitingTimesOutAndThenSucceeds`. Nota de entorno: el ejecutable Rust `folder-sync-lab.exe` (PID 21732) mantenía el mutex canónico durante la sesión; las pruebas verificaron el fallo cerrado contra ese propietario real y ejecutaron la mecánica en un mutex aislado `Global\FolderSyncLab.Execution.test-<pid>`; si el canónico está libre se usa el real. `go test ./internal/lock` ok.
- [x] **T10.7 CLI (sustituto verificable de la UI, 14 pruebas):** Tras la ejecución completa en verde (23:23–23:24) y la compilación del binario (23:24), los intentos posteriores de re-ejecutar `go test` o lanzar binarios recién enlazados en esta sesión quedaron bloqueados al arrancar el proceso hijo (1 hilo, 0 CPU, sin llegar a `main`), incluso para un test binario de `internal/control` (solo biblioteca estándar) y para un `go build` nuevo del CLI ejecutado con `--version`. No se modificó código después de la ejecución completa en verde; el incidente es del entorno del equipo y queda documentado como límite de la evidencia (no se pudo repetir la suite al cierre). Pruebas: `TestVersionHelpAndUsage`, `TestAnalyzeJSONEnvelope`, `TestAnalyzeTextOutput`, `TestAnalyzeRejectsNestedRoots`, `TestAnalyzeSurfacesIssuesForForeignInternalFolder`, `TestSyncEndToEndAndSecondRun` (copia, segunda ejecución sin cambios, reemplazo con versión retenida), `TestSyncWithPlanIssuesCopiesNothing`, `TestSyncConflictSkipsOnlyConflictingItem`, `TestSyncUsageErrors`, `TestLockFailureIsReported`, `TestProfileVolumeChangeBlocksSync`, `TestSyncWithCancelledControlStops`, `TestDefaultDBPathUsesLocalAppData`, `TestErrorsAreTyped`. RED real: expectativas corregidas en `TestSyncEndToEndAndSecondRun` (faltaba crear `sub` y el total de bytes es 11, no 9) y en `TestSyncWithPlanIssuesCopiesNothing` (un conflicto es operación omitida, no `issue`; se separó en `TestSyncConflictSkipsOnlyConflictingItem` y la CLI ahora sale con código 1 cuando hay elementos que requieren decisión). `go test ./cmd/folder-sync-lab` ok.
- [ ] **T10.8 Dashboard Wails + TypeScript — BLOQUEADO / NO IMPLEMENTADO.** No hay `wails3`, no se instaló, no existe `frontend/src/` ni comandos tipados Wails ni pruebas frontend. No se reclama ninguna verificación de UI. La CLI cubre análisis, progreso textual, cancelación y resumen, pero no es el dashboard del diseño.
- [ ] **T10.9 Bidireccional e historial — NO IMPLEMENTADO.** `two_way` se bloquea con issue explícito; no hay base bidireccional, resolución de conflictos ni historial consultable en UI/CLI (la tabla `runs` y el baseline existen para el flujo unidireccional). Los escenarios `planned` no se marcan como aprobados.
- [ ] **T10.10 Reconciliación tras caída — NO IMPLEMENTADA.** El journal durable, el bloqueo de perfiles con intenciones pendientes y el flag `WasAbandoned` existen y están probados; no hay rutina/comando `recover` que reconcilie temporales, versiones y archivos finales, ni marcador común de recuperación en `.folder-sync-lab` para avisar a otras implementaciones. Queda pendiente y documentado como límite.

## Review Focus (riesgos del plan maestro)

- **Misma ruta mediante alias de volumen o junction:** rechazado antes de escribir. `paths.ValidatePair` canonicaliza con `GetFinalPathNameByHandleW`, rechaza reparse points en todos los componentes y compara rutas reales;`.folder-sync-lab` reparse también se rechaza. Pruebas: `TestRejectJunctionAlias`, `TestVerifyComponentsRejectsJunctionInAncestors`, `TestOpenRejectsReparseInternalArea`, `TestNestedJunctionIsNotFollowed`.
- **Archivo que cambia entre análisis y publicación:** el origen se revalida por hash/tamaño con `FILE_SHARE_READ` y el destino por hash contra `ExpectedRight` y de nuevo antes/después de retener la versión; si cambia, se conserva el destino y se reporta fallo. Pruebas: `TestChangedSourceKeepsDestinationUntouched`, `TestChangedSourcePreservesExistingDestination`, `TestDestinationChangesBlocksReplace`, `TestDestinationAppearingBlocksCopyNew`, `TestCreateDirectoryDestinationChangedBlocks`.
- **Destino lleno al conservar una versión:** si la retención falla, el original permanece intacto, el temporal propio se retira, la intención se abandona y el elemento se reporta fallido. No se llenó un disco real; se probó el fallo de retención con un área de versiones bloqueada (`TestRetainFailureKeepsOriginalAndAbandonsIntent`). Falta una prueba con `ERROR_DISK_FULL` real.
- **Caída después de publicar antes de actualizar SQLite:** el journal queda en `Published` y bloquea nuevas ejecuciones del perfil; no se pierde ni se declara éxito. **La reconciliación automática no está implementada** (T10.10); el perfil queda bloqueado para revisión manual. Pruebas de store: `TestFailedFinalizationKeepsPendingRecordAndOldBaseline`, `TestIntentSurvivesRestartBeforeAnyWrite`, `TestOnlyOnePendingIntentPerProfilePreventsOverlap`.
- **Otra implementación con recuperación pendiente:** el mutex común excluye la ejecución concurrente (probado con proceso hijo y observado frente al proceso Rust real) y la base Go tiene `application_id` propio, por lo que no adopta el registro privado de Rust; **no se implementó el marcador común de recuperación** en `.folder-sync-lab` ni la detección de un journal ajeno. Limitación explícita.

## Matriz de aceptación

| Criterio | Estado | Evidencia / límite |
| --- | --- | --- |
| `go test ./... -count=1` completo | Verificado (no repetible al cierre por incidente de entorno) | 124 pruebas de nivel superior en 10 paquetes con tests; todos `ok` (exit 0) el 2026-12-31 23:23–23:24, sobre el código final; los intentos posteriores de lanzar tests/binarios nuevos quedaron bloqueados al arrancar el proceso hijo (ver T10.7) |
| `go vet ./...` | Verificado | Sin diagnósticos (exit 0) |
| `go build -o bin/folder-sync-lab.exe ./cmd/folder-sync-lab` | Verificado | Binario de 10 949 632 bytes; `--help` y `--version` ejecutados con exit 0 |
| `analyze`/`sync` con el binario y mutex canónico | Bloqueado por proceso ajeno | El ejecutable Rust mantenía el mutex; el binario falló cerrado con exit 1. La lógica CLI se verificó con 14 pruebas in-process con lock simulado |
| Escenarios compartidos activos (3 unidireccionales) | Verificado | `TestSharedScenariosValidateAndMatchActiveCases` |
| Escenarios bidireccionales (2 planificados) | Bloqueado explícitamente | No implementados; se verifica el bloqueo |
| Planificador ≥15 casos | Verificado | 30 pruebas en `internal/planner` (26 de reglas + 4 de contrato/escenarios) |
| Escáner Windows real (temp dirs NTFS) | Verificado | `internal/scanner` (12 pruebas) + `internal/paths` (5) + `internal/volume` vía scanner |
| SQLite roundtrip, rollback, migración | Verificado | `internal/store` (23 pruebas) |
| Ejecutor: destino-solo preservado, versión retenida, origen cambiado, segunda ejecución, issues, carpeta ajena, pausa, cancelación, 0 bytes | Verificado | `internal/executor` (22 pruebas) + `internal/backup` (7) |
| Bloqueo entre procesos | Verificado con matiz de entorno | Mecánica en mutex aislado por mutex canónico ocupado por app Rust; fallo cerrado verificado contra el canónico |
| Journal durable | Verificado | Reinicio/reapertura y transiciones en `internal/store` |
| Reconciliación tras caída | Pendiente | Bloquea el perfil; sin `recover` |
| UI Wails + TypeScript | Bloqueado / no verificado | `wails3` ausente; sin frontend |
| exFAT físico | Pendiente | No hay volumen de prueba; solo NTFS |
| Desconexión física / corte de energía | Pendiente | No simulado; solo fallos de BD inyectados y reinicio |
| Rutas >260 caracteres | Pendiente | No probado específicamente |

## Riesgos y criterio de salida

- El port **no está terminado** como aplicación de escritorio: faltan UI Wails, bidireccional, reconciliación automática, marcador común de recuperación, prueba de disco lleno real, exFAT físico, desconexión física y rutas largas.
- La UI solo podrá declararse verificada cuando `wails3` (v3.1.0) se instale de forma local/temporal autorizada, exista frontend React/TypeScript con comandos tipados, `wails3 build` compile de verdad y se ejecute una prueba manual con copias reales entre carpetas temporales.
- No prometer durabilidad absoluta ante corte de energía, cachés de hardware, extracción física o corrupción del sistema de archivos.
