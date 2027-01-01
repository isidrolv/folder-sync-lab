# Folder Sync Lab — port Go (motor + CLI)

Estado real a **2026-12-31**: **motor Go y CLI unidireccional A → B implementados, compilados y probados**. La UI Wails/TypeScript **no está implementada ni verificada** (bloqueada por toolchain ausente, ver más abajo). La sincronización bidireccional y la reconciliación automática tras una caída **no están implementadas** (el planificador bloquea explícitamente `two_way` y el journal deja el perfil bloqueado hasta revisión manual).

No es una entrega completa del alcance de escritorio del diseño; es la porción autónoma y verificable del port. No invoca el motor Rust en ningún momento.

## Resumen de estado

| Área | Estado | Evidencia |
| --- | --- | --- |
| Planificador unidireccional + contrato JSON | Implementado y probado | `internal/planner`, escenarios compartidos activos (3/3) y validador `scenario-v1` |
| Escáner Windows (SHA-256 streaming, junctions, volumen) | Implementado y probado | `internal/scanner`, `internal/paths`, `internal/volume`, `internal/winfs` |
| SQLite local (perfiles, runs, baseline, journal, migraciones) | Implementado y probado | `internal/store`, `modernc.org/sqlite` puro Go |
| Ejecutor seguro unidireccional | Implementado y probado | `internal/executor`, `internal/backup`, `internal/publish`, `internal/stream` |
| Bloqueo entre procesos | Implementado y probado | `internal/lock`, mutex `Global\FolderSyncLab.Execution.v1` |
| CLI `analyze`, `sync`, `--help`, `--version` | Implementado y probado | `cmd/folder-sync-lab` |
| Bidireccional | **No implementado** | Bloqueado explícitamente por el planificador; escenarios `planned` no se ejecutan |
| Reconciliación tras caída | **No implementada** | Journal durable + bloqueo del perfil; no hay comando `recover` |
| UI Wails + TypeScript | **No implementada / bloqueada** | `wails3` no está instalado; no se instaló ni se generó frontend |
| exFAT físico, desconexión física, corte de energía | **No verificado** | Solo se probó NTFS en carpetas temporales |

## Estructura

```text
implementations/go-wails/
├── go.mod, go.sum
├── README.md
├── bin/folder-sync-lab.exe          (generado por go build; ignorado por git)
├── cmd/folder-sync-lab/
│   ├── main.go                      CLI: analyze, sync, --help, --version
│   └── main_test.go
└── internal/
    ├── syncerr/                     errores tipados (InvalidRoot, Changed, Cancelled, ...)
    ├── model/                       contratos JSON + validador scenario-v1
    ├── planner/                     reglas puras A → B (sin E/S) + tests de escenarios
    ├── control/                     pausa/cancelación cooperativa (RunControl)
    ├── winfs/                       envoltorio de APIs Win32 (CreateFile, ReadFile, SetFileTime, ...)
    ├── volume/                      identidad de volumen (GUID+serial), NTFS/exFAT, espacio
    ├── paths/                       validación real de raíces, reparse points, anidamiento
    ├── scanner/                     recorrido + SHA-256 streaming
    ├── backup/                      área `.folder-sync-lab`, marcador y versiones retenidas
    ├── publish/                     MoveFileExW atómico (con/sin reemplazo)
    ├── stream/                      copia por bloques a temporal + verificación releyendo
    ├── store/                       SQLite: profiles, runs, baseline, journal
    ├── executor/                    ejecución segura + journal + resumen/progreso
    ├── lock/                        mutex Win32 global entre procesos
    └── engine/                      orquestación Analyze / Sync para la CLI
```

## Requisitos y dependencias

- Windows 11 x64 (las llamadas Win32 de `winfs`, `paths`, `volume` y `lock` son específicas de Windows).
- Go 1.26 (`go.mod` declara `go 1.26.0`; verificado con `go1.26.5 windows/amd64`). Sin CGO.
- Módulos descargados en la caché local de Go (`GOMODCACHE`), sin instalaciones globales:
  - `golang.org/x/sys v0.51.0` — llamadas Win32.
  - `modernc.org/sqlite v1.64.0` — SQLite real en Go puro (driver `sqlite`), con dependencias indirectas `modernc.org/libc v1.80.1`, `modernc.org/mathutil v1.7.1`, `modernc.org/memory v1.12.1`, `github.com/dustin/go-humanize v1.1.0`, `github.com/google/uuid v1.6.0`, `github.com/mattn/go-isatty v0.0.24`, `github.com/ncruces/go-strftime v1.1.0`, `github.com/remyoudompheng/bigfft v0.0.0-20230129092748-24d4a6f8daec` (ver `go.mod`/`go.sum` para el conjunto exacto).
- **Wails:** no instalado. `wails3` no está en PATH; no se instaló en `.tools/` ni se creó proyecto frontend. La UI queda bloqueada, no terminada.

## Comandos

Desde `implementations/go-wails` (PowerShell):

```powershell
go test ./... -count=1
go vet ./...
go build -o bin/folder-sync-lab.exe ./cmd/folder-sync-lab

.\bin\folder-sync-lab.exe --help
.\bin\folder-sync-lab.exe --version
.\bin\folder-sync-lab.exe analyze C:\ruta\A C:\ruta\B [--json]
.\bin\folder-sync-lab.exe sync C:\ruta\A C:\ruta\B [--db C:\ruta\state.db]
```

- `analyze` es solo lectura: valida raíces, escanea ambas carpetas con SHA-256 y produce el plan. Sale con código 0 aunque haya issues/conflictos (se muestran en la salida).
- `sync` analiza y ejecuta solo si el plan no tiene `issues`. Sale con 0 solo si no hubo fallos, conflictos/pendientes que requieran decisión, cancelación ni journal pendiente; si no, sale con 1. Los errores de uso salen con 2.
- `--json` de `analyze` imprime un sobre con `left`, `right`, `left_volume`, `right_volume` y `plan` (`operations`, `issues`, `transfer_bytes`, conforme al contrato `scenario-v1`).
- `Ctrl+C` durante `analyze`/`sync` solicita cancelación cooperativa entre bloques; los archivos ya publicados se conservan y el temporal propio no publicado se retira.
- La pausa cooperativa (`RunControl.Pause/Resume`) existe y está probada en el motor; la CLI no expone un comando de pausa.
- Base de datos por defecto para `sync`: `%LOCALAPPDATA%\FolderSyncLab\go-wails\state.db` (override con `--db`). `analyze` no abre ni crea la base.

## Reglas de seguridad implementadas

### Planificador (`internal/planner`, `internal/model`)
- Reglas A → B idénticas a los escenarios compartidos activos:
  - solo en A → `copy_new` (archivo) o `create_directory` (directorio), dirección `left_to_right`;
  - igual hash SHA-256 → `unchanged` (aunque cambie la fecha);
  - distinto hash en la misma ruta → `replace` aunque B sea más reciente (A es autoridad);
  - solo en B → `unchanged` retenido, nunca se borra;
  - colisión archivo/directorio (directa o implícita por hijos) → `conflict`, sin operaciones hijas;
  - rutas inválidas/peligrosas (traversal, `\`, `:`, nombres reservados `CON`/`NUL`/`COM1`…, punto/espacio final, componente `.folder-sync-lab` en la raíz, colisiones case-insensitive, archivo como ancestro) → `issues` que bloquean todas las escrituras;
  - desbordamiento de `transfer_bytes` → issue y plan vacío;
  - `two_way` → issue explícito `"Bidirectional planning is not implemented yet; no writes permitted"` y plan sin operaciones (nunca cae a unidireccional).
- Validador propio de `spec/schemas/scenario-v1.schema.json` (propiedades requeridas, `additionalProperties: false`, enums, rangos de enteros, hashes en minúsculas, `modified_time_subsec_nanos` 0..999 999 999) con pruebas de mutaciones inválidas.

### Raíces, volumen y escáner (`internal/paths`, `internal/volume`, `internal/scanner`, `internal/winfs`)
- Solo unidades locales con letra (`C:\...`); se rechazan UNC, rutas de dispositivo, rutas relativas y cualquier punto de reanálisis en la ruta o sus ancestros.
- Canonicalización real con `GetFinalPathNameByHandleW`; rechazo de raíces iguales o anidadas comparando rutas reales en minúsculas.
- Identidad de volumen = GUID de volumen (`GetVolumeNameForVolumeMountPointW`) + número de serie; se reverifica antes/después del escaneo y en `VerifyIdentity`. Solo NTFS y exFAT; unidades fijas o extraíbles.
- Escaneo:
  - SHA-256 por streaming con búfer de 1 MiB y comprobación de metadatos (tamaño, LastWrite, Creation, atributos) antes y después de leer/hashear;
  - archivos abiertos con `FILE_SHARE_READ` (sin permitir escritores mientras se hashea) y `FILE_FLAG_OPEN_REPARSE_POINT`;
  - incluye archivos de 0 bytes, directorios vacíos, Unicode, espacios y ocultos; los inaccesibles/bloqueados se reportan como `issues` con ruta;
  - no sigue symlinks, junctions, EFS, offline ni placeholders de nube: los reporta como issue;
  - `.folder-sync-lab` en la raíz solo se excluye si contiene `owner.json` con `folder-sync-lab`; si existe sin marcador o con marcador ajeno → issue (no se apropia ni modifica). Debajo de la raíz es dato de usuario normal;
  - handles de directorio con `FILE_SHARE_READ` mantienen vivos a los ancestros durante el recorrido;
  - cancelación cooperativa devuelve `ErrCancelled` sin escribir.
- Información de volumen: identidad, sistema de archivos, total, libre, disponible y usado.

### Persistencia SQLite (`internal/store`)
- Un archivo SQLite local por implementación; la Go usa `application_id = 1179864131` (distinto del Rust `1179864130`) y rechaza bases ajenas o con versión futura. No adopta la base de otra implementación aunque se pase por `--db`.
- Esquema v3 con migraciones desde v1/v2: `profiles`, `runs`, `baseline` (hash verificado o `NULL` = ausencia verificada), `journal` (intención durable por operación).
- `PRAGMA journal_mode=WAL`, `synchronous=FULL`, `foreign_keys=ON`, `busy_timeout=5000`, una conexión por proceso.
- Transacciones para guardar perfiles (invalidando baseline/runs si cambia el perfil, salvo journal pendiente), `CommitVerified`, `FinalizeIntent` (baseline + journal en la misma transacción), `AbandonIntent`.
- El journal solo acepta transiciones `Intent → TemporaryVerified → Published → Finalized`; un run obsoleto o con journal pendiente no puede iniciar operaciones ni tocar el baseline.

### Ejecutor (`internal/executor`, `internal/backup`, `internal/stream`, `internal/publish`)
- Un plan con `issues` se rechaza antes de tocar disco (ni siquiera crea `.folder-sync-lab`).
- Antes de escribir se valida el par de raíces y que el run pertenezca al perfil.
- **Revalidación del origen:** el archivo se abre con `FILE_SHARE_READ` (sin escritores), se hashea y se compara contra el snapshot del análisis (`ExpectedLeft`); también se compara tamaño con el plan. Un cambio de contenido (incluso del mismo tamaño) falla el elemento y no toca el destino.
- **Revalidación del destino:** se comprueba contra `ExpectedRight` (ausente/archivo con hash y tamaño esperados) antes de copiar; para `replace` se vuelve a hashear antes de retener la versión y después de retenerla; si cambió, no se publica y se conserva el destino actual.
- **Temporal único:** `.folder-sync-lab/tmp-<32 hex aleatorios>.part` en la raíz de destino (mismo volumen; se excluye del escaneo y se registra en el journal). Se crea con `O_CREATE|O_EXCL`. Decisión: se ubica dentro del área interna en lugar de junto al archivo destino para que un resto tras caída no se confunda con datos de usuario; `MoveFileExW` es atómico dentro del mismo volumen.
- **Copia y verificación:** copia por bloques de 1 MiB, hash mientras copia, `Sync`, relectura completa del temporal para verificar SHA-256 y tamaño antes de publicar. Archivos de 0 bytes completan sin división ni porcentajes ficticios.
- **Publicación:** `MoveFileExW` con `MOVEFILE_WRITE_THROUGH`; `copy_new` sin `MOVEFILE_REPLACE_EXISTING` (si el destino aparece, falla en lugar de sobrescribir); `replace` con `MOVEFILE_REPLACE_EXISTING` solo tras retener la versión anterior en `.folder-sync-lab/versions/<ruta>.<stamp>.bak`. El destino nunca se abre para truncar.
- **Versiones:** copia exclusiva, `Sync` y cierre; si falla la retención el original queda intacto y no se publica. No se borran automáticamente versiones retenidas. Si la publicación falla o el destino cambia durante la retención, se elimina solo la versión recién creada y el temporal propio.
- **Marcador de propiedad:** `.folder-sync-lab` sin `owner.json` o con marcador distinto bloquea la ejecución; tampoco se acepta un `.folder-sync-lab` que sea punto de reanálisis.
- **Journal:** `RecordIntent` antes de crear el temporal; avances a `TemporaryVerified` y `Published`; `FinalizeIntent` tras verificar el destino publicado. Un fallo limpio antes de publicar (origen cambiado, retención fallida, cancelación, colisión) retira el temporal propio y abandona la intención (solo etapas 0/1). Una ambigüedad tras publicar deja la intención pendiente y bloquea el perfil.
- **Conservación de la fecha de modificación:** tras publicar se aplica `SetFileTime` con el LastWrite del origen (mejor esfuerzo; un fallo de metadatos no invalida el contenido ya verificado).
- **Destino-solo:** nunca se borra ni se copia de vuelta; se reporta como `unchanged`/omitido.
- **Cancelación/pausa:** puntos de control entre bloques y antes de cada elemento; cancelar conserva lo ya publicado y limpia solo el temporal propio no publicado.
- **Resumen:** `RunSummary` separa completados, fallidos y omitidos (con error para conflictos/pendientes que requieren decisión), bytes copiados y cancelación; eventos de progreso con fase, bytes y estado.

### Bloqueo entre procesos (`internal/lock`)
- Mutex Win32 `Global\FolderSyncLab.Execution.v1` (`CreateMutexW` + `WaitForSingleObject` + `ReleaseMutex`), mismo nombre que las otras cinco implementaciones.
- `runtime.LockOSThread()` fija el hilo propietario durante la vida del `Guard`; liberar debe hacerse en la misma goroutine (`defer guard.Release()`). Adquisición recursiva en el mismo hilo falla.
- `WasAbandoned()` expone si el propietario anterior terminó sin liberar; el bloqueo de escrituras tras caída se apoya además en el journal pendiente.
- La CLI adquiere este mutex para `analyze` y `sync`; si está ocupado, falla cerrado con `"Another synchronization is active"`.

## Decisiones y divergencias respecto a la referencia Rust

1. **Temporal dentro de `.folder-sync-lab`** (mismo volumen, excluido del escaneo) en vez de junto al destino; ver arriba.
2. **Revalidación más estricta:** el plan compartido no incluye hashes del destino; el motor Go pasa `ExpectedLeft`/`ExpectedRight` desde el análisis al ejecutor. Así un origen modificado con el mismo tamaño se bloquea (en Rust el plan solo acota bytes) y un destino modificado entre análisis y reemplazo se bloquea antes de retener/publicar.
3. **Fallo limpio antes de publicar abandona su propia intención y borra su temporal**, en lugar de dejar el perfil bloqueado para siempre. Una caída del proceso (sin limpieza) o un fallo después de publicar sí dejan el journal pendiente.
4. **`create_directory` se maneja sin journal de hash** (no hay contenido ni hash); es idempotente y valida que el destino no haya cambiado de tipo.
5. **Base SQLite con `application_id` propio** (`1179864131`) y mismas tablas/versión 3; no comparte archivo con Rust.
6. **Fecha de modificación** del origen aplicada al destino publicado (mejor esfuerzo); Rust de referencia no la aplicaba.
7. **Conflictos/pendientes:** se omiten con error `"Requires manual decision"` y la CLI sale con código 1 si quedan pendientes, aunque los elementos independientes sí se copian (el plan no tiene `issues`).

## Límites y trabajo pendiente (honesto)

- **UI Wails + TypeScript: no implementada.** `wails3` no está instalado; no se descargó ni se generó frontend, no hay ventana ni dashboard. No se declara terminada la aplicación de escritorio.
- **Bidireccional: no implementado.** El planificador bloquea `two_way`; los dos escenarios `planned` de `spec/scenarios/bidirectional.json` se omiten y las pruebas verifican que quedan bloqueados.
- **Reconciliación tras caída: no implementada.** El journal es durable y bloquea nuevas ejecuciones/ediciones de perfil, pero no existe comando ni rutina que reconcilie temporales, versiones y archivos finales, ni se escribe el marcador común de recuperación en el área interna. La recuperación requiere revisión manual (o trabajo futuro).
- **exFAT físico:** el código acepta exFAT y NTFS, pero solo se probó NTFS en carpetas temporales del equipo; no se validó un volumen exFAT real.
- **Desconexión física / corte de energía:** no probados. Los tests cubren rollback de transacciones y persistencia del journal tras cerrar y reabrir la base, no un dispositivo desconectado ni falta real de espacio.
- **Rutas muy largas (>260 caracteres):** no probadas específicamente; no se auditó el comportamiento de `\\?\` en todas las rutas.
- **Metadatos:** no se preservan ACL, propietarios, flujos alternativos NTFS ni atributos especiales; solo contenido y, en mejor esfuerzo, fecha de modificación.
- **Pausa en CLI:** solo existe en el motor (`RunControl`); la CLI únicamente ofrece cancelación con Ctrl+C.
- **Concurrencia:** una sola transferencia activa; no hay copias paralelas.

## Verificación ejecutada (2026-12-31)

- `go test ./... -count=1` — **exit 0**; 124 pruebas de nivel superior en 10 paquetes con tests, todos `ok` (cmd 14, planner 30, model 3, control 4, paths 5, scanner 12, backup 7, store 23, executor 22, lock 4). Paquetes sin tests propios: `engine`, `publish`, `stream`, `syncerr`, `volume`, `winfs` (se ejercitan indirectamente desde los anteriores).
- `go vet ./...` — **exit 0**, sin diagnósticos.
- `go build -o bin/folder-sync-lab.exe ./cmd/folder-sync-lab` — **exit 0**; binario de 10 949 632 bytes en `implementations/go-wails/bin/folder-sync-lab.exe`.
- `.\bin\folder-sync-lab.exe --version` y `--help` — **exit 0**, salida correcta.
- `analyze`/`sync` con el binario real: **bloqueados durante esta sesión** porque el ejecutable Rust `implementations/rust-tauri/target/release/folder-sync-lab.exe` (PID 21732, lanzado desde Explorer, sin responder) mantenía abierto `Global\FolderSyncLab.Execution.v1`; el binario falló cerrado con `error: Changed since validation: Another synchronization is active` y exit 1. No se mató el proceso ajeno. La lógica CLI completa (analyze JSON/texto, sync, versiones retenidas, segunda ejecución, conflictos, issues, errores de uso) está verificada por las 14 pruebas in-process de `cmd/folder-sync-lab` con un lock simulado, y las pruebas de `engine`/`executor` cubren el mismo flujo. Queda pendiente repetir `analyze`/`sync` con el binario cuando el mutex canónico esté libre.
- Nota de entorno sobre el mutex: las pruebas de `internal/lock` detectaron el propietario externo (fallo cerrado correcto de exclusión entre implementaciones) y, para verificar la mecánica sin matar un proceso ajeno, usaron un mutex aislado `Global\FolderSyncLab.Execution.test-<pid>`; cuando el mutex canónico está libre, las pruebas usan directamente el nombre real. El nombre canónico está fijado por constante y probado (`TestMutexNameIsTheSharedContract`).
- Nota de entorno posterior a la verificación: después de la ejecución completa en verde (23:23–23:24) y de compilar el binario, los intentos posteriores de re-ejecutar `go test` o de lanzar binarios Go recién enlazados en esta sesión quedaron bloqueados al arrancar el proceso hijo (1 hilo, 0 CPU, sin ejecutar `main`), incluso para un binario de prueba de `internal/control` (solo biblioteca estándar) y para un `go build` nuevo del CLI ejecutado con `--version`. No se modificó código después de la ejecución completa en verde; el binario construido a las 23:24 y los resultados de 23:23–23:24 son los artefactos verificados. El incidente es del entorno del equipo (bloqueo/escaneo de ejecutables nuevos), no un fallo reproducido en el código.
