# Folder Sync Lab — Ruby (motor + CLI; UI GTK3 bloqueada)

Port Ruby independiente de Folder Sync Lab. El motor no invoca Rust ni binarios
externos: las operaciones de Windows usan Fiddle contra `kernel32.dll` y la
persistencia usa el gem `sqlite3` ya instalado.

## Estado real (2026-12-31)

| Componente | Estado | Evidencia |
| --- | --- | --- |
| Modelo y planificador unidireccional | Verificado | `test/planner_test.rb`, `test/scenarios_test.rb` contra `spec/scenarios/*.json` y schema compartido |
| Escáner Windows real | Verificado en NTFS temporal | `test/scanner_test.rb` (SHA-256 streaming, Unicode, espacios, ocultos, junctions, bloqueos, volumen) |
| Persistencia SQLite + journal durable | Verificado | `test/store_test.rb`, `test/journal_test.rb` (migraciones, rollback inyectado, roundtrip) |
| Ejecutor seguro y versiones | Verificado en NTFS temporal | `test/executor_test.rb` (copia por bloques, reemplazo con versión, origen/destino cambiados, pausa/cancelación, cero bytes, carpeta ajena) |
| Bloqueo Win32 entre procesos | Verificado (mecánica completa + contrato/fail-closed real) | `test/lock_test.rb` 4/18 PASS; el mutex común estaba ocupado por un proceso Rust externo, así que la mecánica entre procesos/abandono se probó con nombre aislado y el nombre real se comprobó fail-closed |
| CLI `analyze` / `sync` | Verificado con runner CLI aislado por mutex externo; binario real fail-closed verificado | `bin/folder-sync-lab`, `test/cli_test.rb` 5/59 PASS; smoke manual con hashes iguales y solo-destino conservado |
| UI GTK3 | **BLOQUEADA / NO EJECUTADA** | El gem `gtk3` y el runtime GTK3 no están disponibles; no se instaló software global ni se sustituyó por otra UI |
| Bidireccional | **BLOQUEADA explícitamente** | `Planner.plan(..., mode: :two_way)` devuelve incidencia y cero operaciones; escenarios `planned` solo se validan de formato |
| Recuperación automática tras caída | **Pendiente / no implementada** | El journal durable persiste etapas y bloquea nuevas ejecuciones, pero no existe reconciliador automático |
| Instalador / distribución GTK | Pendiente | Sin empaquetado ni build de escritorio |

No se declara una aplicación de escritorio terminada: la entrega verificada es
motor + CLI + pruebas. La UI GTK3 queda bloqueada por falta de `gtk3`/GTK3.

## Requisitos y versiones comprobadas

- Windows 11 x64, Ruby 4.0.6 x64-mingw-ucrt (scoop), Bundler 4.1.1.
- Gems locales usados (ninguno descargado por este port): `sqlite3` 2.9.6
  (`x64-mingw-ucrt`), `minitest` 6.0.6, `rake` 13.4.2, `fiddle` 1.1.8,
  `json` 2.21.2 (default 2.18.0). El gemspec declara `sqlite3`, `fiddle` y
  `json`; `bundle install --local` resolvió 8 gems sin red y generó
  `Gemfile.lock`.
- `gtk3` 4.4.0 y el runtime GTK3: **ausentes**; no se instalaron.

## Estructura

```text
implementations/ruby-gtk/
  Gemfile / Gemfile.lock / folder_sync_lab.gemspec / Rakefile
  bin/folder-sync-lab
  lib/folder_sync.rb
  lib/folder_sync/core/{model,planner,scenario,control,store,versions,executor,cli}.rb
  lib/folder_sync/windows/{native,volume,paths,scanner,publish,lock}.rb
  lib/folder_sync/ui/gtk_app.rb        # marcador bloqueado, no funcional
  test/*_test.rb
  test/support/{schema_validator,win32_helpers,lock_child,cli_runner}.rb
```

## Comandos

Desde `implementations/ruby-gtk`:

```powershell
bundle exec rake test
# alternativa sin Bundler:
ruby -Ilib -Itest test/planner_test.rb
ruby -Ilib -Itest -e 'Dir["test/*_test.rb"].sort.each { |f| require File.expand_path(f) }'

ruby bin/folder-sync-lab --help
ruby bin/folder-sync-lab --version
ruby bin/folder-sync-lab analyze C:\ruta\origen C:\ruta\destino --json
ruby bin/folder-sync-lab sync    C:\ruta\origen C:\ruta\destino --db C:\ruta\state.db --json
```

- `analyze` solo lee y no crea `.folder-sync-lab` ni modifica las carpetas.
- `sync` analiza y ejecuta el plan unidireccional A → B.
- La base SQLite por defecto es `%LOCALAPPDATA%\FolderSyncLab\ruby-gtk\state.db`
  (override con `--db PATH` o `FOLDER_SYNC_LAB_RUBY_DB`).
- `analyze` y `sync` adquieren el mutex común
  `Global\FolderSyncLab.Execution.v1`; si otra operación del laboratorio está
  activa, fallan cerrado con `Another synchronization is active`.
- Códigos de salida: `0` éxito, `1` error operativo / ejecución con fallos o
  cancelada, `2` error de uso.
- `Ctrl+C` durante `analyze`/`sync` solicita cancelación cooperativa.

## Resultados de verificación (2026-12-31)

- `bundle exec rake test` → **97 runs, 567 assertions, 0 failures, 0 errors,
  0 skips** (planner 21/156, scenarios 5/28, control 4/8, scanner 14/69,
  store 13/39, journal 11/49, executor 20/141, lock 4/18, cli 5/59).
- `ruby -Ilib -Itest -e 'Dir["test/*_test.rb"].sort.each { |f| require File.expand_path(f) }'`
  → mismos **97 runs, 567 assertions, 0 failures, 0 errors, 0 skips**.
- Smoke manual con carpetas temporales: `analyze --json` detectó `copy_new`,
  `create_directory` y `unchanged` sin crear `.folder-sync-lab`; `sync` terminó
  `completed=3 failed=0 skipped=2 copied_bytes=7 cancelled=false`; hashes
  SHA-256 iguales origen/destino; `solo-destino.txt` conservado; marcador
  `owner.json = "folder-sync-lab"`; segundo `analyze` con `transfer_bytes=0` y
  todo `unchanged`.
- **Condición del entorno**: durante toda la sesión un proceso externo
  `folder-sync-lab.exe` de Rust (PID 21732, lanzado desde explorer, con lectura
  activa de ~35 GB) retuvo el mutex común `Global\FolderSyncLab.Execution.v1`.
  No se terminó ese proceso ajeno. El binario real `ruby bin/folder-sync-lab ...`
  falló cerrado correctamente (`exit 1`, `error: Another synchronization is
  active`); el smoke anterior y la mecánica completa de exclusión/abandono se
  ejecutaron con el mismo código usando un nombre de mutex de prueba aislado
  (`test/support/cli_runner.rb`, `lock_child.rb`). Cuando el mutex común esté
  libre, los mismos tests usan automáticamente el nombre compartido real y
  conviene repetir el smoke con el binario real sin runner aislado.

## Reglas y decisiones de implementación

- **Planificador puro** (`core/planner.rb`): reproduce las reglas del diseño y
  de la referencia Rust sin copiar código: solo en A → `copy_new` (o
  `create_directory`); igual hash → `unchanged`; distinto hash → `replace`
  aunque B sea más reciente; solo en B → `unchanged` retenido; colisiones
  archivo/directorio o padres implícitos → `conflict`; rutas inválidas,
  reservadas en raíz (`.folder-sync-lab`), nombres reservados Windows,
  duplicados case-insensitive, hashes inválidos, issues de snapshot u overflow
  de bytes → incidencia y cero operaciones. `mode: :two_way` se bloquea con
  incidencia explícita.
- **Escenarios compartidos**: `test/support/schema_validator.rb` valida los
  JSON contra el schema real `spec/schemas/scenario-v1.schema.json` (subconjunto
  de JSON Schema usado) y `Scenario.load_file` los carga al modelo Ruby.
- **Escáner** (`windows/scanner.rb`): SHA-256 por bloques de 1 MiB, metadatos
  antes/después de leer, directorios vacíos, Unicode/espacios, archivos ocultos,
  incidencias de acceso, puntos de reanálisis/junctions/EFS/offline/cloud
  reportados y nunca seguidos. El área `.folder-sync-lab` solo se excluye en la
  raíz y solo si `owner.json` contiene `folder-sync-lab`; si existe sin marcador
  se reporta incidencia. Un `.folder-sync-lab` anidado es dato de usuario.
- **Rutas y volúmenes** (`windows/paths.rb`, `windows/volume.rb`): solo raíces
  absolutas con letra de unidad local; se rechazan UNC y puntos de reanálisis en
  cualquier componente; canonicalización con `File.realpath` y comprobación
  adicional con `File.identical?`; rechazo de raíces iguales o anidadas. La
  identidad de volumen combina GUID (`GetVolumeNameForVolumeMountPointW`) y
  número de serie (`GetVolumeInformationW`), y se revisa antes/después del
  escaneo y en `verify_identity`. Solo NTFS/exFAT; capacidad con
  `GetDiskFreeSpaceExW`.
- **SQLite** (`core/store.rb`): schema v3 con `application_id = 1179864130`,
  tablas `profiles`, `runs`, `baseline`, `journal`; migraciones transaccionales
  v1/v2 → v3; `foreign_keys ON`, WAL, `synchronous FULL`; transacciones
  `IMMEDIATE`; triggers de fallo inyectado prueban rollback completo. Cambiar
  un perfil invalida sus runs/baseline antiguos y se bloquea si hay journal
  pendiente. La base solo actualiza baseline con entradas verificadas.
- **Journal durable** (`store.rb` + `executor.rb`): por operación registra
  `intent → temporary_verified → published → finalized`; la finalización y el
  baseline se confirman en una misma transacción. Si algo falla antes de
  publicar, el ejecutor borra su temporal exclusivo y descarta la intención solo
  si el borrado fue seguro. Si se cae el proceso o falla después de publicar,
  la intención queda pendiente y bloquea nuevas ejecuciones del perfil (no hay
  reconciliador automático todavía).
- **Ejecutor** (`core/executor.rb`, `core/versions.rb`, `windows/publish.rb`):
  - Rechaza planes con issues antes de abrir el área interna.
  - Temporal exclusivo hermano del destino: `.fsl-tmp-<pid>-<16 hex>` en el
    mismo directorio, creado con `CREAT|EXCL`.
  - Copia por bloques de 1 MiB con checkpoints de pausa/cancelación; SHA-256 del
    origen antes de copiar, durante la copia y del temporal releído; revalida
    metadatos del origen antes/después y antes de publicar; si se aportan
    snapshots del análisis, exige que origen y destino sigan coincidiendo.
  - Nunca trunca el destino. Publica con `MoveFileExW` (`WRITE_THROUGH`); solo
    `replace` usa `REPLACE_EXISTING`, mientras `copy_new` falla si el destino
    apareció tras la revalidación.
  - Antes de reemplazar copia la versión actual a
    `.folder-sync-lab/versions/<ruta>/<nombre>.<ns>.bak` con archivo exclusivo,
    `fsync` y limpieza de parciales propios; no borra versiones antiguas.
  - Marcador `owner.json` = `folder-sync-lab`; una carpeta `.folder-sync-lab`
    ajena o sin marcador bloquea la ejecución sin apropiarse de su contenido.
  - Conserva archivos solo-destino (nunca se borran), completa archivos de cero
    bytes sin división por cero y conserva la fecha de modificación de forma
    best-effort tras publicar.
- **Bloqueo** (`windows/lock.rb`): `CreateMutexW` / `WaitForSingleObject` /
  `ReleaseMutex` / `CloseHandle` vía Fiddle sobre
  `Global\FolderSyncLab.Execution.v1`; guardia ligada al hilo propietario,
  adquisición recursiva misma hebra rechazada, `WAIT_ABANDONED` expuesto con
  `was_abandoned?` y liberación explícita (`with_lock` usa `ensure`).
- **CLI** (`core/cli.rb`): `analyze` y `sync`, salida humana o JSON, sin invocar
  Rust; `analyze` no abre SQLite. El resumen JSON de `sync` usa claves
  camelCase (`copiedBytes`, `cancelled`, etc.) como la referencia.

## Límites honestos y pendientes

- **UI GTK3 bloqueada**: no hay gem `gtk3` ni runtime GTK3; no se instaló nada
  globalmente ni se sustituyó por Tk/Qt/otra UI. `lib/folder_sync/ui/gtk_app.rb`
  es solo un punto de entrada que falla de forma explícita (`GtkUnavailable`);
  no se ejecutó ni se incluye como prueba pasada. No hay dashboard, selector de
  carpetas, perfiles en UI ni distribución GTK.
- **Bidireccional**: bloqueada; `TwoWay` no cae a unidireccional. Los escenarios
  bidireccionales compartidos están en `stage: planned` y solo se valida su
  formato.
- **Recuperación tras caída**: journal durable y detección de bloqueo sí; falta
  reconciliador que inspeccione temporales/versiones/finales y decida el estado
  tras un corte. No se declara éxito ni se actualiza baseline tras una caída.
- **exFAT**: el código acepta el sistema de archivos, pero solo se probó en
  volumen NTFS temporal local; exFAT físico queda pendiente de validación.
- **Desconexión física / unidad extraíble**: se comprueba identidad de volumen
  y se revalida, pero no se simuló extracción física ni cambio de unidad a
  mitad de copia.
- **Disco lleno**: no se llenó un disco real; se probó rollback transaccional con
  trigger inyectado. El fallo de copia/versionado antes de publicar limpia
  temporales/parciales propios y no toca el destino.
- **Rutas largas (>260) / `\\?\`**: no se manejaron ni probaron explícitamente;
  se rechazan prefijos UNC/verbatim y el temporal usa nombre corto.
- **Carreras y consistencia**: no se retienen handles de directorios ancestros
  durante el recorrido (a diferencia de la referencia Rust); se mitiga con
  revalidación de componentes/identidad y metadatos antes/después, sin prometer
  instantánea de archivos en uso.
- **Metadatos**: se conserva mtime best-effort; no se prometen ACL, propietarios,
  atributos especiales, ADS ni metadatos extendidos. No hay propagación de
  borrados. Sin red, nube, vigilancia, VSS ni copias diferenciales.
- **Bloqueo**: no se validaron permisos del mutex global entre distintos
  usuarios/sesiones; el guard no se libera automáticamente si se abandona sin
  `release` dentro del proceso (el sistema operativo lo libera al terminar el
  proceso y el siguiente observa `WAIT_ABANDONED`).
- **Dependencias**: no se descargó ninguna; `bundle install --local` resolvió
  contra gems ya instalados y generó `Gemfile.lock`.
