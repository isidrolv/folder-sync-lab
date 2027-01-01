# SDD ledger — plan: docs/superpowers/plans/2026-11-16-folder-sync-implementation-plan.md

## Retoma

Usuario autorizó continuar después de la pausa documental. Ejecución nativa, sin instalar herramientas globales. Solo el directorio nuevo folder-sync-lab contiene cambios de esta ejecución.

Ruling: No hay repositorio Git en este proyecto; no crear worktree ni commits en el workspace padre — no es un repositorio y no existe historial que aislar. Conservar el trabajo en el directorio exclusivo del proyecto; inicialización de Git pendiente de consentimiento. Coste: sin checkpoints Git hasta inicializar.
Ruling: Las herramientas auxiliares de ejecución que requieren Git se sustituyen por este registro persistente — no existe repositorio. Coste: registrar verificaciones manualmente.
Ruling: No hay herramientas MCP de grafo accesibles en esta sesión; no hay código previo que descubrir. Para futuros archivos usar lectura exacta y declarar límites, sin afirmar consultas MCP.

## Pre-flight

- T2 → T3/T8: Snapshot, Entry y plan compartidos. Separar planificación pura de I/O; rutas relativas validadas antes de acceder al disco.
- T3 → T5/T7: RunControl y volumen compartidos; su definición queda en control/model para evitar dependencias circulares.
- T4 → T5/T6/T8: confirmar base solo tras verificación; diario precede publicación, base sigue después.
- T5/T6 → T7: estados y eventos tipados; UI no puede afirmar completado por porcentaje de copia.
- T2–8 → T9–13: escenarios JSON versionados, no código Rust compartido.
- Ruling: schema JSON usa SHA-256 hexadecimal de 64 caracteres, enteros no negativos y rechaza campos desconocidos. Si un snapshot contiene incidencias, no planificar escrituras en rutas afectadas ni descendientes. Coste: algunos archivos requerirán reanálisis aunque sean accesibles después.

## Estado

- Tarea 1: auditoría inicial documentada en toolchains.md y windows-build-matrix.md. MSVC confirmado mediante enlace real del crate y sus pruebas. Build de Tauri aún no realizado; faltan comprobaciones detalladas de requisitos/versiones de los ports sin toolchain. No marcar la matriz desktop como terminada.
- Tarea 2: complete — 18 pruebas de reglas + 2 pruebas de contrato/schema = 20 PASS con `cargo test --workspace --locked`; `cargo clippy --workspace --all-targets -- -D warnings` y formato correctos. Sin commits: no hay repositorio inicializado.
- Tarea 3: complete en NTFS Windows local — validación de pares, rechazo de reparsepoints, guardas de directorio, información de volumen, SHA-256 por bloques, incidencias de acceso y fechas con nanosegundos. 11 tests de scanner + 3 de control. exFAT y desconexión física pendientes de validación específica.
- Tarea 4: complete — SQLite con identidad de aplicación, migraciones transaccionales v1→v2, perfiles, ejecuciones y base por perfil. 11 tests de persistencia con rollback mediante trigger de fallo inyectado.
- Tarea 5: en curso — preparación inmutable/revalidación read-only y primitiva de transferencia a stream temporal no publicado, sin ejecutor ni publicación. Faltan validación de rutas al escribir, apertura exclusiva del temporal real, memoria medida con archivo real, versiones, revalidación por archivo, espacio, pausa en transferencia real y todas las pruebas de executor. Tarea 6 (diario, exclusión y recuperación) debe integrarse antes de permitir publicación, no después.
- Tarea 5: complete en lo esencial — ejecutor con temporal exclusivo, verificación SHA-256 antes y después, publicación por renombrado en el mismo volumen, versiones retenidas, progreso por elemento, pausa/cancelación y registro durable por operación.
- Tarea 6: parcial — mutex Win32 entre procesos y journal SQLite v3 (intención → temporal verificado → publicado → finalizado con baseline en la misma transacción). Falta el reconciliador de recuperacion tras caida y el marcador comun entre las seis versiones.
- Tarea 7: parcial — app de escritorio Tauri operativa: selector de carpetas, analisis, dashboard con unidades/resumen/lista/progreso, copia verificada y cancelacion. Frontend estatico sin empaquetador (dist/ con HTML+CSS+JS). Falta instalador NSIS, tema oscuro y verificacion en alta resolucion.
- Tareas 8–14: pendientes; la bidireccional sigue bloqueada de forma explicita y las otras cinco versiones no existen.
- Última suite completa: 101 PASS (29 binarios de prueba, 0 fallos); formato y Clippy sin avisos. Comandos: `cargo fmt --all --check`, `cargo clippy --workspace --all-targets -- -D warnings`, `cargo test --workspace`. Tests con TEMP/TMP del proceso apuntando al directorio aprobado opencode; sin cambios globales.
- Ejecutable: `implementations/rust-tauri/target/release/folder-sync-lab.exe` (10,7 MB). Arranca y abre la ventana "Folder Sync Lab" verificado en esta sesion.

## Evidencia y revisión de esta entrega

- RED inicial: 14/14 tests de reglas fallaron frente al planificador vacío; GREEN tras implementar reglas.
- RED adicional: 2 casos de padres inconsistentes/conflictivos fallaron; GREEN tras bloquear descendientes.
- Revisión independiente limitada al planificador encontró dos problemas: directorios implícitos con archivo padre en el otro lado y timestamp del schema fuera de i64.
- Corrección verificada: 2 pruebas de directorios implícitos y 1 de timestamp vieron RED; después toda la suite 20/20 PASS. La revisión no cubre una aplicación completa, pues no existe todavía.
- Clippy detectó un bucle de validación que siempre hacía panic en la primera iteración; reemplazado por colección de errores y aserción; lint y suite posteriores aprobados.

## Decisiones adicionales

Ruling: Ante cualquier incidencia del snapshot, bloquear todo el plan, no solo su ruta — simplifica seguridad mientras no existe reanálisis parcial. Coste: menor disponibilidad ante un solo archivo inaccesible.
Ruling: Los escenarios TwoWay se guardan como planned y se valida su formato, pero no su comportamiento hasta tarea 8; el planificador devuelve incidencia y cero escrituras para TwoWay. Coste: bidireccional aún no utilizable, no se cuenta como implementado.
Ruling: Las dependencias Rust locales se resuelven con Cargo y quedan fijadas en Cargo.lock; no se instalan toolchains ni aplicaciones globales. Coste: descarga normal de crates y caché administrada por Cargo.
Ruling: jsonschema 0.33 se usa solo en pruebas, con características remotas deshabilitadas. Coste: dependencia de test conservadora; revisar actualización antes de distribución.

## Segunda entrega: scanner y SQLite

- RED scanner: ocho casos fallaron ante stubs; el rechazo de junctions se completó junto al caso que permite raíces válidas. GREEN con lectura real de temporales NTFS.
- RED control: las tres pruebas fallaron ante el control vacío. GREEN con Mutex/Condvar; cancelar despierta trabajadores pausados y no se revierte al reanudar.
- RED SQLite: nueve casos de éxito/rollback fallaron antes de implementación. Los dos casos exclusivamente de rechazo ya pasaban contra el stub; se verificaron además sus caminos válidos en la suite. GREEN con SQLite real embebido.
- Revisión independiente de solo lectura de scanner, rutas, volumen, control y persistencia detectó dos hallazgos P2: nombre reservado aplicado a subcarpetas y pérdida de precisión subsegundo.
- Ambos se reprodujeron con nuevas pruebas fallidas y quedaron corregidos: la reserva solo afecta el primer componente y Entry añade `modified_time_subsec_nanos` (default 0 para fixtures anteriores, rango 0..999999999). Pruebas de schema y de rechazo de fracciones inválidas también vieron RED antes del GREEN.
- Verificación final: 47/47 tests aprobados. Sin aplicación gráfica, ejecutor o copia todavía. La revisión no cubre esos componentes inexistentes ni afirma seguridad global del producto terminado.

Ruling: Store añade `begin_run(run_id, profile_id)` para resolver el perfil de `commit_verified` — la firma original del plan no explicaba esa relación. Coste: executor debe registrar cada ejecución antes de guardar resultados.
Ruling: Cambiar rutas, volúmenes o modo de un perfil invalida sus ejecuciones/base antiguas dentro de una transacción — no reutilizar un historial bajo otro par. Coste: reanálisis completo; cuando exista recuperación, no permitir editar perfiles con operaciones pendientes.
Ruling: SQLite usa biblioteca embebida rusqlite 0.37 y schema v2 con application_id 1179864130 — compila en el toolchain comprobado sin instalar servidor. Coste: revisar actualizaciones de SQLite/rusqlite antes de distribuir.
Ruling: La carpeta interna de raíz se trata como colisión hasta tarea 6; no se adopta una carpeta sin marker verificado — todavía no hay propietario que reconocer. Coste: directorios con ese nombre en raíz requieren intervención, no se omiten silenciosamente.
Ruling: Para tarea 5, `execute(&SyncPlan, ...)` no basta: el plan solo contiene acciones/rutas y no incluye raíces, hashes de análisis ni perfil. Introducir un contexto preparado inmutable con perfil, raíces validadas, snapshots y plan; revalidarlo antes de escribir. Coste: ajustar la firma planificada y el puente Tauri futuro, sin cambiar reglas funcionales.

## Tercera entrega parcial — 2026-11-17

- Grafo indexado `C-Users-isidr-projects-folder-sync-lab`, modo fast, generación 2026-11-17T16:21:53Z; sin gaps registrados en los seis archivos consultados, pero cobertura reportó `metadata_changed`, por lo que se leyeron fuentes directamente.
- RED de `prepared.rs`: cinco pruebas fallaron frente al stub; tres pruebas solo negativas ya pasaban por bloqueo. GREEN con ocho pruebas sobre perfiles y árboles temporales reales. `PreparedSync` no escribe carpetas ni habilita publicación; revalidación completa requiere revalidación adicional por archivo y exclusión durante operaciones futuras.
- RED de `stream.rs`: tres pruebas fallaron ante stub, cuatro pruebas negativas pasaban con rechazo total. GREEN con siete pruebas usando streams en memoria. Copia por bloques, SHA-256 al leer y al releer temporal, progreso por fase y cancelación. No se han probado aún I/O de copia real, disco lleno, reemplazo, journal o recovery.
- Suite completa: 62/62 PASS, `cargo fmt --all --check` y `cargo clippy --workspace --all-targets --locked -- -D warnings` aprobaron. No se instalaron herramientas globales ni se escribió en carpetas personales de usuario.
- Ruling: unir tareas 5 y 6 antes de permitir cualquier publicación — publicar sin registro durable contradice seguridad del diseño; coste: la funcionalidad de copia completa se entrega más tarde.
- Ruling: `copy_to_unpublished` acepta un stream vacío creado por el futuro ejecutor y solo calcula/verifica contenido; no crea, publica, sincroniza ni limpia archivos. Coste: no es una API de sincronización segura por sí misma y no debe conectarse directamente a la interfaz.

## Quinta entrega — ejecutor y app de escritorio

- RED del ejecutor: siete pruebas fallaron frente a la ausencia de ejecucion (copia, reemplazo con version, conservacion de exclusivos, origen modificado, cancelacion, area interna ajena, segunda ejecucion sin cambios). GREEN con ejecucion real sobre carpetas temporales NTFS.
- El bloqueo global se movio del motor a la capa de aplicacion: el motor no decide el alcance del bloqueo y las pruebas pueden ejecutarse en paralelo. Se anadio `acquire_lab_lock_waiting` para que la ventana informe "ocupado" en lugar de fallar de inmediato.
- El temporal del journal vive en `.folder-sync-lab/` y tiene su propia validacion (`valid_temporary_path`), porque la validacion de rutas de usuario rechaza ese nombre por diseno. El area interna se reconoce solo con su marcador de propiedad; una carpeta sin marcador bloquea la ejecucion.
- Verificacion manual del ejecutable: analisis con 5 archivos, 2 por copiar, 26 B, unidades NTFS con 475 GB totales y 12 GB disponibles; tras sincronizar, los hashes SHA-256 del destino coinciden con el origen, el archivo exclusivo del destino se conserva y el area interna queda creada.
- Defectos encontrados mirando la pantalla, no por lectura de codigo: (1) `display: flex` anulaba el atributo `hidden` y mostraba el resumen vacio; (2) faltaba `withGlobalTauri` en `tauri.conf.json`, por lo que `window.__TAURI__` no existia y ningun boton respondia; (3) faltaba crear el directorio de la base de datos y la primera sincronizacion fallaba al abrirla. Cada defecto tiene ahora una prueba que lo detecta.
- Pruebas nuevas: contrato frontend/Rust (los comandos invocados estan registrados), contrato de configuracion (puente global, frontendDist, permiso de dialogo), ubicacion de la base de datos, flujo de escritorio y reemplazo con version retenida.
- Suite completa: 101 PASS. `cargo fmt --all --check` y `cargo clippy --workspace --all-targets -- -D warnings` aprobados. El ejecutable de release arranca y muestra la ventana.
- Ruling: el frontend de la app es HTML/CSS/JS estatico servido desde `dist/`, sin empaquetador ni `node_modules` — reduce dependencias y hace que `cargo build` produzca el ejecutable directamente, a costa de perder componentizacion y tipado estatico. Los contratos se verifican con pruebas Rust sobre los archivos, no con un runner de JS.
- Ruling: `execute` recibe un contexto `Execution` en lugar de ocho argumentos posicionales — mantiene la firma legible; los ports deben adoptar la misma idea con su propio lenguaje.
- Ruling: el ejecutable se entrega como artefacto suelto en `target/release/` y no como instalador NSIS; el bundle se documenta como pendiente. Coste: el usuario debe copiar el `.exe` y sus dependencias de WebView2 ya presentes en Windows 11.
- Limitaciones honestas: la recuperacion tras caida a mitad de ejecucion sigue sin reconciliador (el diario permite detectarla pero no resolverla); la bidireccional esta bloqueada; no hay perfiles guardados ni historial en la interfaz; la validacion manual se hizo con carpetas sinteticas en NTFS local, no con exFAT ni con desconexion fisica.

## Sexta entrega — README general del proyecto

- Reescrito el `README.md` raiz: descripcion del proyecto, tabla de las seis versiones con su estado real, principios de seguridad, cuatro ejemplos de uso y una seccion de instalacion por version con comandos concretos.
- Versiones de herramientas verificadas en esta sesion contra las fuentes oficiales, no de memoria: .NET 10.0.404 (LTS) y canales 8.0/9.0/10.0/11.0; Wails v3.1.0 (estable, publicada el 2026-11-01) con `go install github.com/wailsapp/wails/v3/cmd/wails3@v3.1.0` ejecutado de verdad en un GOBIN temporal y eliminado despues; PySide6 6.12.0 con rueda `cp310-abi3-win_amd64` y `requires-python <3.16,>=3.10`; gem `gtk3` 4.4.0; RubyInstaller 4.0.9-1 con DevKit; RAD Studio 13.2 / Delphi 13.2; Tauri 2.12.6 y tauri-plugin-dialog 2.8.4 en Cargo.lock.
- `wails3 doctor` ejecutado en este equipo: WebView2 157.0.4341.46, Go WebView2Loader presente, "Your system is ready for Wails development"; marca NSIS, MSIX Packaging Tool y SignTool como no instalados, que solo hacen falta para empaquetar.
- El README indica que `winget` NO existe en este equipo (Windows 11 Home sin App Installer) y da la alternativa de descarga manual para cada instalador.
- Verificado con script que todas las rutas y enlaces internos del README existen, que la carpeta del ejecutable esta donde se indica, que los escenarios y documentos enlazados existen y que las carpetas de las cinco versiones pendientes siguen sin crearse.
- Ruling: el README describe como "planificada" toda version sin codigo y da sus comandos previstos en lugar de enlaces a una aplicacion inexistente. Coste: la guia no es un manual paso a paso de versiones que aun no existen; evita prometer ejecutables que no hay.
- Ruling: los requisitos se citan como "version comprobada" solo cuando se verificaron en este equipo o contra la fuente oficial en esta sesion; Delphi queda marcado como no verificado por falta de licencia. Coste: los numeros de .NET, Go, Python y Ruby habran de revisarse al implementar cada port.
- Limitacion: el README no documenta la recuperacion ni la bidireccional porque no existen; esa seccion queda en "pendiente" explicito.

## Septima entrega — publicacion en GitHub

- Repositorio remoto `https://github.com/isidrolv/folder-sync-lab`, rama `main`, visible al publico. El remoto solo tenia un commit "Initial commit" con la licencia GPL-3.0; el local estaba en `master` con un commit propio. Se renombro la rama a `main` y se integro `origin/main` con `--allow-unrelated-histories` para conservar la licencia sin perder la historia del proyecto.
- Defecto detectado antes de commitear: `.gitignore` excluia `**/dist/`, que es la carpeta del frontend escrito a mano de Tauri. Sin esos tres archivos `cargo build` no genera el `.exe`. Se corrigio con una excepcion explicita para `implementations/rust-tauri/dist/` y el frontend quedo versionado.
- Se declaro `license = "GPL-3.0-or-later"` en los dos crates para que coincidan con el LICENSE del repositorio, y se anadio `.gitattributes` con finales de linea LF para los archivos compartidos entre las seis versiones.
- El `.exe` y `target/` siguen fuera del repositorio por `.gitignore`: son artefactos de compilacion de 10,7 MB, no codigo fuente.
- Verificacion posterior al push: clon limpio desde GitHub, `cargo build --release --locked` desde cero (6 min 33 s), ejecutable generado de 10,7 MB, ventana "Folder Sync Lab" abierta correctamente y 101 pruebas aprobadas. El clon de verificacion se elimino despues.
- Ruling: se integro la historia remota en vez de forzar el push. Un `--force` habria sustituido el commit de la licencia GPL en el remoto. Coste: la historia tiene un commit de merge, sin cambios en el contenido final.
- Ruling: el `.exe` no se versiona. Quien quiera el binario lo compila con `cargo build --release -p folder-sync-lab-desktop` o usa un release de GitHub. Coste: el repositorio no sirve el binario listo para descargar.
- Limitacion: el push se hizo con la credencial de `gh` ya autenticada en este equipo; no se configuro ningun credencial nuevo ni se modifico la configuracion global de Git mas alla del repositorio local.

## Cuarta entrega parcial

- Exclusión: mutex Win32 `Global\\FolderSyncLab.Execution.v1`, con guardia ligada al hilo, detección de abandono si el objeto sigue existiendo, rechazo de adquisición recursiva y prueba de procesos separados. Si el último handle desaparece Windows destruye el mutex; por eso el futuro ejecutor debe comprobar siempre el journal/marker durable, nunca solo `was_abandoned`. Los permisos para otros usuarios y sesiones no se han validado.
- SQLite migrado a v3: journal de intenciones, transición secuencial, una intención pendiente por perfil, bloqueo de cambios del perfil mientras haya recuperación pendiente y finalización con actualización de baseline en una misma transacción. El journal aún no captura todos los datos necesarios para recuperar reemplazos y no permite concluir que recuperación esté terminada.
- Revisión independiente detectó cuatro problemas: carrera al modificar perfil, finalización no atómica, base actualizable durante recuperación / por ejecución antigua y alias de nombre temporal. Se movió la lectura del perfil a transacción inmediata; se exige finalizar y guardar baseline juntos; se bloquean runs/baseline obsoletos o pendientes; se rechaza alias con diferencia de mayúsculas/minúsculas. Las reglas completas de equivalencia de nombres Windows y la verificación de identidad del temporal siguen siendo trabajo del ejecutor y su revisión.
- RED visto en test de adquisición recursiva, cinco pruebas iniciales journal, transición sin baseline, alias y arranque con recuperación pendiente y run obsoleto. Las pruebas de bloqueo de baseline y rollback complementarias se añadieron después de la corrección, no se observó un RED aislado para ellas.
- Pruebas de integración: transferencia de un archivo de 3 MiB a un temporal sin publicar, cancelación y error de lectura preservando el destino de prueba. No comprueban aún renombrado, reemplazo, agotamiento real de disco ni recuperación por caída.
- Último comando completo `cargo test --workspace --locked`: 78 pruebas aprobadas; `cargo fmt --all --check` y `cargo clippy --workspace --all-targets --locked -- -D warnings` aprobados. No se han ejecutado las otras aplicaciones; ninguna existe todavía.
- RED→GREEN: `pending_recovery_blocks_a_new_preview_and_revalidation` impide análisis/revalidación si hay journal pendiente en la misma base. El marker entre implementaciones y la exclusión integrada siguen pendientes.
- Ruling: una sola intención pendiente por perfil y `begin_run` bloqueado mientras exista una — simplifica la recuperación y evita transacciones superpuestas, a costa de paralelismo. Journal no impone por sí solo exclusión entre perfiles o entre aplicaciones.
- Ruling: se prohíbe finalizar via `advance_intent`; `finalize_intent` incorpora la base de forma transaccional — evita perder el marcador tras una caída entre pasos, a costa de obligar al futuro ejecutor a suministrar evidencia verificada.

## Octava entrega — verificación del 2026-12-31

- Recuento corregido: la suite tiene **99 pruebas** (`cargo test --workspace --locked -- --list` lista 99). Las cifras anteriores de 101 incluían dos ejecuciones anidadas de `child_probe` lanzadas por la prueba de exclusión entre procesos; no son pruebas adicionales. Se actualizó la cifra en `README.md`, `docs/windows-build-matrix.md` y el plan.
- `cargo fmt --all --check`: sin cambios pendientes.
- `cargo clippy --workspace --all-targets --locked -- -D warnings`: sin avisos.
- `cargo test --workspace --locked`: 99 aprobadas, 0 fallos, 0 ignoradas.
- `cargo clean --release -p folder-sync-lab-desktop` y `cargo build --release --locked -p folder-sync-lab-desktop`: compilación limpia del paquete de escritorio en 1 min 11 s; `target/release/folder-sync-lab.exe` de 11 225 088 bytes (10,7 MB), SHA-256 `842A94DC97F9AD0CA4F86426C283B45D36500358CDE433AE3FB7857CBE1E2CE6`.
- Validación de arranque: el ejecutable inicia, abre la ventana "Folder Sync Lab" y se cierra de forma ordenada.
- Validación del README: todos los enlaces internos y rutas citadas existen; el frontend está en `implementations/rust-tauri/dist/` (tres archivos versionados) y las cinco versiones restantes siguen sin carpeta.

## Novena entrega — sitio de documentación con MkDocs (2026-12-31)

- Se añadió `mkdocs.yml` (tema Material for MkDocs 9.8.0, idioma español, paleta clara/oscura automática, búsqueda y validación `strict`) con navegación a la portada, la bitácora, las herramientas, la matriz de compilación, el diseño y el plan.
- Se creó `docs/index.md` como portada del sitio (resumen, tabla de versiones, principios de seguridad, capturas y estado verificado) y `requirements-docs.txt` con `mkdocs==1.6.1` y `mkdocs-material==9.8.0`.
- `site/` se añadió a `.gitignore`; el README enlaza el sitio publicado y documenta `mkdocs build --strict` y `mkdocs gh-deploy`.
- `mkdocs build --strict`: 7 páginas HTML generadas (incluida `404.html`), 99 enlaces internos comprobados y 0 roto.
- Publicación: `mkdocs gh-deploy` genera y empuja la rama `gh-pages`; GitHub Pages queda sirviendo el sitio en https://isidrolv.github.io/folder-sync-lab/.
- Aviso no bloqueante de Material for MkDocs: su fin de vida está anunciado para el 2027-05-05; Zensical se ofrece como sucesor. Se mantiene Material for MkDocs 9.8.0 mientras siga recibiendo correcciones.

## Décima entrega — ports Go, Python y Ruby; C# y Delphi bloqueados (2026-12-31)

- **Alcance:** se ejecutaron en paralelo los ports cuyo toolchain base está disponible (Go 1.26.5, Python 3.15.2 y Ruby 4.0.6). Cada uno es autónomo, no invoca el motor Rust y consume los escenarios compartidos. Los tres entregan motor unidireccional, escáner Windows real, SQLite con baseline/runs/journal, ejecutor seguro con versiones retenidas, bloqueo Win32 `Global\FolderSyncLab.Execution.v1` y CLI; ninguno implementa bidireccional ni reconciliador automático tras caída (quedan bloqueados explícitamente).
- **Go (`implementations/go-wails/`):** `go vet ./...` limpio; `go test ./... -count=1` → **124 pruebas** en 10 paquetes (cmd 14, planner 30, model 3, control 4, paths 5, scanner 12, backup 7, store 23, executor 22, lock 4); `go build -o bin/folder-sync-lab.exe ./cmd/folder-sync-lab` → 10 949 632 bytes. SQLite con `modernc.org/sqlite v1.64.0` (Go puro, `application_id` propio 1179864131), Win32 con `golang.org/x/sys v0.51.0`. **Incidente de entorno:** tras la ejecución completa en verde (23:23–23:24), el equipo dejó de arrancar ejecutables Go nuevos (procesos bloqueados al inicio, 1 hilo, 0 CPU, incluso paquetes sin cambios); no se pudo repetir la suite en la sesión de cierre. `wails3` no está instalado: UI Wails no implementada.
- **Python (`implementations/python-pyside/`):** suite en `.venv` local (PySide6 6.12.0, ignorado por git) con `QT_QPA_PLATFORM=offscreen` → **98 passed, 0 skipped** tras cerrarse la instancia Rust que ocupaba el mutex global (corrida previa con la app abierta: 97 passed, 1 skipped); con Python global sin PySide6 → 95 passed, 2 skipped. La mecánica entre procesos también se verificó con nombre de mutex aislado. Smoke real del CLI: análisis, sincronización, hashes iguales, solo-destino conservado, versión previa retenida, cero bytes y segunda ejecución sin cambios. UI PySide6 mínima validada headless; sin PyInstaller ni prueba manual en pantalla.
- **Ruby (`implementations/ruby-gtk/`):** `bundle install --local` sin red; `bundle exec rake test` → **97 runs, 567 assertions, 0 failures, 0 errors, 0 skips** (planner 21, scenarios 5, control 4, scanner 14, store 13, journal 11, executor 20, lock 4, cli 5). Smoke real del CLI con mutex de prueba aislado mientras el proceso Rust ocupaba el global; fallo cerrado verificado con el nombre real. `gtk3` y GTK3 ausentes: UI GTK3 bloqueada/no ejecutada, sin sustituir por otra tecnología.
- **C# (`docs/superpowers/plans/csharp-wpf-implementation-plan.md`) y Delphi (`docs/superpowers/plans/delphi-vcl-implementation-plan.md`):** planes específicos escritos; sin código, compilación ni pruebas porque no hay `dotnet`/SDK 10 ni RAD Studio/Delphi/licencia en el equipo.
- **Nuevo `.gitignore`:** excepción para `implementations/ruby-gtk/bin/` (el CLI Ruby es fuente versionada); el binario Go de `bin/` y `.venv` de Python siguen ignorados.
- **Documentación:** README, portada MkDocs, matriz de compilación, auditoría de herramientas, plan maestro y navegación del sitio actualizados con estados honestos: solo Rust es app de escritorio completa; Go/Python/Ruby son parciales verificados; C#/Delphi planificados y bloqueados.
- **Decisión:** no se marcó como terminado ningún port sin UI de escritorio ni se instaló software global; los bloqueos de toolchain se documentan en lugar de fingir builds.



