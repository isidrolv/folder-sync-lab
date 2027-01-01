# Matriz de compilación Windows 11 x64

Última actualización: **2026-12-31**. Distingue prerrequisitos, pruebas ejecutadas, artefactos y bloqueos reales. Los escenarios físicos (exFAT, desconexión, corte de energía) siguen sin verificar en todas las implementaciones.

| Versión | Entorno | Pruebas | Build / distribución | Pendiente o bloqueo |
| --- | --- | --- | --- | --- |
| Rust + Tauri | Rust 1.99.1, MSVC, WebView2; completo | **99 pruebas** pasadas; `cargo fmt` y `cargo clippy --locked -D warnings` sin avisos | Ejecutable release de 10,7 MB en `target/release/folder-sync-lab.exe`; arranca y abre ventana; validado a mano (análisis + copia real) | Bidireccional, reconciliador de recuperación, perfiles/historial en UI, instalador NSIS y tema oscuro |
| C# + WPF | **Bloqueado:** sin `dotnet` en PATH ni SDK en `C:\Program Files\dotnet` | No ejecutadas | No compilado; sin carpeta de código | Plan escrito en `docs/superpowers/plans/csharp-wpf-implementation-plan.md`; falta .NET SDK 10 |
| Go + Wails | Go 1.26.5 y módulos `x/sys v0.51.0` + `modernc.org/sqlite v1.64.0`; `wails3` **ausente** | **124 pruebas** en 10 paquetes (`go test ./... -count=1`), `gofmt` y `go vet` limpios | Motor + CLI compilados: `implementations/go-wails/bin/folder-sync-lab.exe` (10 949 632 bytes, ignorado por git) | UI Wails/TypeScript sin implementar (`wails3` ausente), bidireccional, reconciliador, empaquetado |
| Python + PySide6 | Python 3.15.2; PySide6 6.12.0 solo en `.venv` local (ignorado por git); pytest 9.2.0 | **98 passed, 0 skipped** en `.venv` con `QT_QPA_PLATFORM=offscreen` (con la app Rust abierta: 97 passed, 1 skipped por el mutex global); 95 passed, 2 skipped con Python global sin PySide6 | Motor + CLI verificados con smoke real; UI PySide6 validada headless; **sin ejecutable PyInstaller** | Bidireccional, reconciliador automático, prueba manual de UI, PyInstaller/instalador |
| Ruby + GTK3 | Ruby 4.0.6 x64-mingw-ucrt (scoop), Bundler 4.1.1, sqlite3 2.9.6, minitest 6.0.6; `gtk3` y GTK3 **ausentes** | **97 runs, 567 assertions, 0 failures, 0 errors, 0 skips** (`bundle exec rake test`) | Motor + CLI verificados con smoke real; UI GTK3 bloqueada/no ejecutada | UI GTK3 (gem y runtime ausentes), bidireccional, reconciliador, distribución |
| Delphi + VCL | **Bloqueado:** sin `dcc64`, `dcc32`, `bds` ni `msbuild`; sin RAD Studio/licencia | No ejecutadas | No compilado; sin carpeta de código | Plan escrito en `docs/superpowers/plans/delphi-vcl-implementation-plan.md`; falta RAD Studio 13.2 Win64 y licencia |

## Notas de evidencia

- **Rust:** verificado el 2026-12-31 con compilación limpia del paquete de escritorio y arranque real de la ventana.
- **Go:** la suite completa y el build quedaron registrados en verde el 2026-12-31 (23:23–23:24). Minutos después, el entorno de este equipo dejó de arrancar ejecutables Go nuevos (procesos bloqueados al inicio, 1 hilo, 0 CPU, incluso para paquetes sin cambios), por lo que no se pudo repetir la suite en la sesión de cierre; el incidente es del entorno, no del código.
- **Python:** UI y pruebas ejecutadas en `.venv` local. Durante la validación inicial la instancia Rust abierta en el escritorio mantenía el mutex global y `test_shared_lab_mutex_blocks_other_processes` quedó omitida (97 passed, 1 skipped); al cerrarse esa instancia se repitió la suite completa: **98 passed, 0 skipped**.
- **Ruby:** suite completa en verde y smoke real del CLI con mutex de prueba aislado mientras la instancia Rust mantenía el mutex común; el fallo cerrado con el mutex común también se verificó.
- **C# y Delphi:** solo se redactaron los planes específicos exigidos por el plan maestro; no hay código ni compilación que declarar.

## Comandos reproducibles por implementación

```powershell
# Rust
cd implementations/rust-tauri; cargo test --workspace --locked; cargo clippy --workspace --all-targets --locked -- -D warnings; cargo build --release --locked -p folder-sync-lab-desktop

# Go (motor + CLI)
cd implementations/go-wails; go vet ./...; go test ./... -count=1; go build -o bin/folder-sync-lab.exe ./cmd/folder-sync-lab

# Python
cd implementations/python-pyside; .\.venv\Scripts\python.exe -m pytest

# Ruby (motor + CLI)
cd implementations/ruby-gtk; bundle exec rake test

# C# (previsto, no ejecutado)
cd implementations/csharp-wpf; dotnet test; dotnet publish -c Release -r win-x64 --self-contained true

# Delphi (previsto, no ejecutado)
msbuild implementations\delphi-vcl\FolderSyncLab.dproj /p:Configuration=Release /p:Platform=Win64
```

## Límites

No se instaló software global ni se alteró PATH/registro. Las dependencias locales de cada port quedaron en la caché del gestor correspondiente (Cargo, Go modules, `.venv` de Python ignorado por git y gems ya instaladas para Ruby). No se ha ensayado exFAT físico, extracción física, equipo limpio, firma de instaladores ni build de las seis aplicaciones de escritorio.
