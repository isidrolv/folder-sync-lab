# Folder Sync Lab

Sincronizador de carpetas para Windows con interfaz de escritorio, construido seis veces en seis tecnologías para comparar aproximaciones y aprender cada ecosistema.

El producto de un vistazo: eliges una carpeta de origen y otra de destino, la aplicación las analiza y te muestra **qué va a copiar y qué va a reemplazar antes de tocar nada**. Después copias con verificación de contenido, sin eliminar nunca los archivos que solo existen en el destino.

| | Versión | Lenguaje | Interfaz | Estado |
| --- | --- | --- | --- | --- |
| 1 | **Rust** | Rust 1.99 | Tauri 2 + WebView2 | **Funcional** — ejecutable entregado |
| 2 | C# | .NET 10 / C# 14 | WPF | **Planificada** — bloqueada: falta .NET SDK 10 |
| 3 | Go | Go 1.26 | Wails 3 + WebView2 | **Parcial** — motor + CLI probados; UI Wails pendiente (`wails3` ausente) |
| 4 | Python | Python 3.10–3.15 | PySide6 / Qt 6 | **Parcial** — motor + CLI + UI PySide6 (headless) verificados; sin empaquetar |
| 5 | Ruby | Ruby 4.x (RubyInstaller) | GTK3 / Ruby-GNOME | **Parcial** — motor + CLI probados; UI GTK3 bloqueada (`gtk3` ausente) |
| 6 | Delphi | Object Pascal | VCL | **Planificada** — bloqueada: falta RAD Studio/licencia |

Las seis versiones comparten la misma especificación funcional, los mismos escenarios de prueba en JSON (`spec/scenarios/`) y las mismas reglas de seguridad. Ninguna comparte código con las demás: cada una implementa el motor por completo, para poder comparar de verdad.

> **Alcance real a 2026-12-31:** solo Rust es una aplicación de escritorio completa y verificada. Go, Python y Ruby tienen motor unidireccional, SQLite, journal, bloqueo Win32 y CLI probados con carpetas temporales NTFS; Python además tiene UI PySide6 validada en modo headless. Ninguno implementa aún bidireccional ni reconciliación automática tras caída, y C# y Delphi siguen bloqueados por toolchain. El detalle está en la sección [Estado del proyecto](#estado-del-proyecto).

---

## Principios de seguridad

Estas reglas son parte del contrato y todas las versiones deben cumplirlas:

- **Unidireccional por defecto.** La copia va del origen al destino. La bidireccional es opcional y hoy está bloqueada de forma explícita hasta existir historial y detección de conflictos.
- **Nunca se propagan eliminaciones.** Un archivo que solo existe en el destino se conserva, siempre.
- **El destino nunca se trunca.** Cada copia se escribe en un temporal del mismo volumen, se verifica con SHA-256 y se publica con un renombrado.
- **Las versiones anteriores se conservan** en `.folder-sync-lab\versions` dentro del destino.
- **El análisis no escribe nada.** Solo lee, calcula hashes y devuelve un plan.
- **Un bloqueo entre procesos** impide que dos instancias trabajen a la vez.
- **Cada operación se registra antes de publicar**, para poder detectar una ejecución interrumpida.

> Esta herramienta no es un sustituto de una copia de seguridad. Prueba siempre primero con carpetas de prueba.

---

## Ejemplos de uso

### Caso 1 — Copiar fotos de una cámara al portátil

```
Origen:   E:\DCIM\100CANON
Destino:  D:\Fotos\2026
```

Analizas, ves que hay 1.284 archivos nuevos (48,2 GB) y pulsas **Sincronizar**. Los archivos del portátil que no están en la cámara no se tocan.

### Caso 2 — Reflejar una carpeta de trabajo

```
Origen:   C:\Proyectos\documentos
Destino:  E:\Respaldos\documentos
```

La copia se hace por bloques con SHA-256. Si un archivo cambia mientras se copia, la operación se cancela y el destino conserva la versión anterior.

### Caso 3 — Revisar antes de decidir

Añade al destino un archivo que no existe en el origen. El dashboard lo lista como **Sin cambios** y el archivo permanece intacto después de sincronizar.

### Caso 4 — Reemplazar conservando el histórico

Modifica `informe.pdf` en el origen. El plan lo marca como **Reemplazar**. Tras sincronizar, el destino tiene la versión nueva y la anterior queda en `.folder-sync-lab\versions\informe.pdf.<marca>.bak`.

### Verificación manual recomendada

```powershell
# 1. Crear dos carpetas de prueba
$origen = "$env:TEMP\prueba\origen"; $destino = "$env:TEMP\prueba\destino"
New-Item -ItemType Directory -Force -Path $origen, $destino | Out-Null

# 2. Preparar contenido
Set-Content "$origen\nuevo.txt" -Value 'hola'
Set-Content "$destino\conservar.txt" -Value 'no tocar'

# 3. Comparar hashes antes y después de sincronizar desde la aplicación
Get-FileHash "$origen\nuevo.txt", "$destino\nuevo.txt" -Algorithm SHA256
```

---

## Instalación por versión

> **Nota sobre `winget`:** los comandos con `winget` de esta guía son la vía recomendada, pero este equipo **no tiene `winget` disponible** (Windows 11 Home sin App Installer). Si te ocurre lo mismo, descarga cada instalador desde la web oficial del fabricante; los enlaces están al lado de cada requisito. Los comandos `cargo`, `go`, `dotnet`, `python` y `pip` sí funcionan tal cual.

### 1. Rust + Tauri — disponible ahora

Requiere: **Rust**, **Microsoft C++ Build Tools** y **WebView2** (ya incluido en Windows 11).

| Requisito | Versión comprobada | Notas |
| --- | --- | --- |
| Rust | 1.99.1 (MSVC) | `rustup show` |
| Visual Studio 2022 | Community, con `VC.Tools.x86.x64` | SDK de Windows 10.0.26100.0 instalado |
| WebView2 | 157.0.4341.46 | Ya presente en Windows 11 |

```powershell
# Instalar Rust (si no lo tienes)
winget install Rustlang.Rustup
# sin winget: descarga rustup-init.exe desde https://rustup.rs

# Instalar las C++ Build Tools (si no las tienes)
winget install Microsoft.VisualStudio.2022.Community
# sin winget: instalador en
# https://visualstudio.microsoft.com/visual-cpp-build-tools/
# marca la carga "Desarrollo para el escritorio con C++"

# Verificar que WebView2 está presente
Get-ItemProperty 'HKLM:\SOFTWARE\WOW6432Node\Microsoft\EdgeUpdate\Clients\*' |
  Where-Object { $_.name -like '*WebView2*' } | Select-Object name, pv
```

Compilar y ejecutar:

```powershell
cd implementations/rust-tauri

# El ejecutable de escritorio
cargo build --release --locked -p folder-sync-lab-desktop
.\target\release\folder-sync-lab.exe

# Modo desarrollo, con recarga del frontend
cargo tauri dev

# Pruebas
cargo test --workspace --locked
cargo clippy --workspace --all-targets --locked -- -D warnings
```

El frontend es HTML, CSS y JavaScript estático en `implementations/rust-tauri/dist/`; no necesita Node ni empaquetador. `cargo build` produce el `.exe` directamente.

---

### 2. C# + WPF

Requiere: **.NET SDK 10** (canal LTS, SDK 10.0.404) con la carga de escritorio de Windows.

```powershell
winget install Microsoft.DotNet.SDK.10
# sin winget: instalador en https://dotnet.microsoft.com/download/dotnet/10.0
dotnet --list-sdks
```

El proyecto usará `net10.0-windows` con `<UseWPF>true</UseWPF>`, que incluye el runtime de Windows Desktop. Comandos previstos (no ejecutados):

```powershell
cd implementations/csharp-wpf
dotnet restore
dotnet build -c Release
dotnet test
dotnet publish -c Release -r win-x64 --self-contained true
```

Estado: **planificada y bloqueada**. El plan específico está en [docs/superpowers/plans/csharp-wpf-implementation-plan.md](docs/superpowers/plans/csharp-wpf-implementation-plan.md); no hay código ni carpeta `implementations/csharp-wpf/` porque el 2026-12-31 no hay `dotnet` en PATH ni SDK en `C:\Program Files\dotnet`.

---

### 3. Go + Wails 3

Requiere: **Go 1.26+**; la UI Wails requiere además el **CLI de Wails v3**, que no está instalado en este equipo.

| Requisito | Estado comprobado (2026-12-31) |
| --- | --- |
| Go | 1.26.5 windows/amd64, disponible |
| Wails CLI | Ausente en PATH y en `%USERPROFILE%\go\bin`; no se instaló |
| WebView2 | 157.0.4341.46 |
| SQLite | `modernc.org/sqlite v1.64.0` (Go puro, sin CGO) |
| Win32 | `golang.org/x/sys v0.51.0` |

Lo implementado y verificado es el **motor unidireccional + CLI** (sin UI):

```powershell
cd implementations/go-wails

go vet ./...
go test ./... -count=1
go build -o bin/folder-sync-lab.exe ./cmd/folder-sync-lab

.\bin\folder-sync-lab.exe --version
.\bin\folder-sync-lab.exe analyze C:\ruta\A C:\ruta\B [--json]
.\bin\folder-sync-lab.exe sync C:\ruta\A C:\ruta\B [--db C:\ruta\state.db]
```

Estado: **parcial verificado**. Suite Go: **124 pruebas** en 10 paquetes (planner 30, model 3, control 4, paths 5, scanner 12, backup 7, store 23, executor 22, lock 4, cmd 14), `go vet` limpio y binario de 10 949 632 bytes. La UI Wails/TypeScript no existe todavía (`wails3` ausente). Plan: [docs/superpowers/plans/go-wails-implementation-plan.md](docs/superpowers/plans/go-wails-implementation-plan.md); detalle en [implementations/go-wails/README.md](implementations/go-wails/README.md).

---

### 4. Python + PySide6

Requiere: **Python 3.11+** (probado con 3.15.2). El motor y la CLI usan solo la biblioteca estándar; la UI requiere **PySide6 6.12.0**.

```powershell
cd implementations/python-pyside

# Entorno virtual local con UI y pruebas (ya creado en este equipo como .venv, ignorado por git)
python -m venv .venv
.\.venv\Scripts\Activate.ps1
pip install -e ".[ui,test]"

# CLI
python -m folder_sync --version
python -m folder_sync analyze C:\ruta\A C:\ruta\B [--json]
python -m folder_sync sync C:\ruta\A C:\ruta\B

# UI PySide6
python -m folder_sync.ui

# Pruebas
python -m pytest
```

Estado: **parcial verificado**. Motor unidireccional, CLI, SQLite, journal, bloqueo Win32 y UI PySide6 mínima implementados. Suite final en `.venv` con `QT_QPA_PLATFORM=offscreen`: **98 passed, 0 skipped** (con la instancia Rust abierta en el escritorio la corrida previa dio 97 passed, 1 skipped: la prueba del mutex global `Global\FolderSyncLab.Execution.v1`). La UI se validó en modo headless, no manualmente en pantalla. Pendiente: bidireccional, reconciliador automático tras caída, prueba manual de la ventana y empaquetado PyInstaller (no ejecutado). Plan: [docs/superpowers/plans/python-pyside-implementation-plan.md](docs/superpowers/plans/python-pyside-implementation-plan.md); detalle en [implementations/python-pyside/README.md](implementations/python-pyside/README.md).

---

### 5. Ruby + GTK3

Requiere: **Ruby 4.x** con Bundler y el gem `sqlite3` para el motor/CLI; la UI requiere además **GTK3** y el gem `gtk3`, ausentes en este equipo.

```powershell
cd implementations/ruby-gtk

bundle install --local   # o bundle install si hace falta resolver gems
bundle exec rake test

ruby bin/folder-sync-lab --version
ruby bin/folder-sync-lab analyze C:\ruta\A C:\ruta\B [--json]
ruby bin/folder-sync-lab sync C:\ruta\A C:\ruta\B
```

Estado: **parcial verificado**. Motor unidireccional, CLI, SQLite, journal, bloqueo Win32 y pruebas Minitest implementados: **97 runs, 567 assertions, 0 failures, 0 errors, 0 skips** con `bundle exec rake test` (Ruby 4.0.6 x64-mingw-ucrt, `sqlite3` 2.9.6, `minitest` 6.0.6). La UI GTK3 está **bloqueada/no ejecutada**: el gem `gtk3` y el runtime GTK3 no están instalados; no se sustituyó por otra UI. Pendiente: UI GTK3, bidireccional, reconciliador automático, distribución e instalador. Plan: [docs/superpowers/plans/ruby-gtk-implementation-plan.md](docs/superpowers/plans/ruby-gtk-implementation-plan.md); detalle en [implementations/ruby-gtk/README.md](implementations/ruby-gtk/README.md).

---

### 6. Delphi + VCL

Requiere: **RAD Studio 13.2** o superior con la edición de escritorio que incluya Delphi y **DUnitX**.

```pascal
// En Delphi IDE: File > Open Project, luego:
// Project > Options > Delphi Compiler > Target platform = Win64
```

Compilación desde la línea de comandos con `msbuild` o `dcc64` (no ejecutada):

```powershell
# Con Visual Studio Build Tools y el generador de RAD Studio
msbuild implementations\delphi-vcl\FolderSyncLab.dproj /p:Configuration=Release /p:Platform=Win64
```

Pruebas con DUnitX desde el IDE, o con el runner de consola:

```powershell
# TTestRunner desde la consola de RAD Studio
implementations\delphi-vcl\bin\Win64\Release\FolderSyncLab.Tests.exe
```

Notas: VCL y el compilador son **comerciales**; hace falta licencia. El 2026-12-31 no hay `dcc64`, `dcc32`, `bds` ni `msbuild` disponibles en este equipo.

Estado: **planificada y bloqueada**. El plan específico está en [docs/superpowers/plans/delphi-vcl-implementation-plan.md](docs/superpowers/plans/delphi-vcl-implementation-plan.md); no hay código ni carpeta `implementations/delphi-vcl/` porque falta el toolchain y la licencia.

---

## Estructura del repositorio

```
folder-sync-lab/
├── mkdocs.yml                  Configuración del sitio (Material for MkDocs)
├── requirements-docs.txt       Dependencias de documentación con versión fija
├── docs/
│   ├── index.md                Portada del sitio publicado
│   ├── superpowers/specs/      Diseño aprobado (contrato funcional)
│   ├── superpowers/plans/      Plan de implementación por tareas
│   ├── progress.md             Bitácora: decisiones, rulings y evidencia
│   ├── toolchains.md           Herramientas detectadas en el equipo
│   ├── windows-build-matrix.md Estado de compilación por versión
│   └── screenshots/            Capturas del dashboard
├── spec/
│   ├── schemas/                Contratos JSON versionados
│   └── scenarios/              Escenarios compartidos por las seis versiones
├── fixtures/                   Generadores de datos sintéticos
└── implementations/
    ├── rust-tauri/             Versión funcional de escritorio (Rust + Tauri)
    │   ├── crates/sync-core/   Motor: reglas, escáner, ejecutor, persistencia
    │   ├── desktop/            Aplicación Tauri (comandos Rust)
    │   └── dist/               Frontend HTML/CSS/JS
    ├── go-wails/               Port Go: motor + CLI probados (UI Wails pendiente)
    ├── python-pyside/          Port Python: motor + CLI + UI PySide6 (headless)
    └── ruby-gtk/               Port Ruby: motor + CLI probados (UI GTK3 bloqueada)
```

## Comandos de verificación

### Rust (referencia)

```powershell
cd implementations/rust-tauri
cargo fmt --all --check
cargo clippy --workspace --all-targets --locked -- -D warnings
cargo test --workspace --locked
cargo build --release --locked -p folder-sync-lab-desktop
```

Estado verificado el 2026-12-31: **99 pruebas aprobadas** (la prueba de exclusión entre procesos lanza procesos hijos que ejecutan `child_probe`; esas ejecuciones anidadas no son pruebas adicionales), formato y Clippy sin avisos. El ejecutable de release (`implementations/rust-tauri/target/release/folder-sync-lab.exe`, 10,7 MB) se compiló desde cero tras limpiar el paquete de escritorio, arranca y abre la ventana **Folder Sync Lab**.

### Go

```powershell
cd implementations/go-wails
go vet ./...
go test ./... -count=1
go build -o bin/folder-sync-lab.exe ./cmd/folder-sync-lab
```

**124 pruebas** en 10 paquetes, `go vet` sin avisos y build correcto (10 949 632 bytes) el 2026-12-31. La ejecución completa quedó registrada en verde; en una sesión posterior del mismo día el equipo dejó de arrancar ejecutables Go nuevos (procesos bloqueados al inicio, 0 CPU, incluso para paquetes sin relación con los cambios), por lo que no se pudo repetir la suite en esta sesión. El binario ya compilado (`bin/folder-sync-lab.exe`) funcionó con `--version`/`--help` antes de ese incidente.

### Python

```powershell
cd implementations/python-pyside
$env:QT_QPA_PLATFORM = "offscreen"
.\.venv\Scripts\python.exe -m pytest
```

**98 passed, 0 skipped** en `.venv` con PySide6 6.12.0 (con la instancia Rust abierta en el escritorio la corrida previa dio 97 passed, 1 skipped por el mutex global). Con el Python global sin PySide6: 95 passed, 2 skipped (UI omitida).

### Ruby

```powershell
cd implementations/ruby-gtk
bundle exec rake test
```

**97 runs, 567 assertions, 0 failures, 0 errors, 0 skips** (Ruby 4.0.6, `sqlite3` 2.9.6, `minitest` 6.0.6).

### C# y Delphi

Sin suite ejecutada: no hay `dotnet` ni RAD Studio/Delphi en el equipo. Sus planes están escritos y ambos ports quedan bloqueados por toolchain.

## Estado del proyecto

**Listo y verificado (2026-12-31):**

- **Rust + Tauri:** aplicación de escritorio completa para el flujo unidireccional (análisis, dashboard, copia verificada, versiones, journal, pausa/cancelación, bloqueo).
- **Go:** motor unidireccional, SQLite, journal, bloqueo Win32 y CLI, con 124 pruebas y binario compilado; UI Wails pendiente.
- **Python:** motor unidireccional, SQLite, journal, bloqueo Win32, CLI y UI PySide6 mínima validada en modo headless; sin empaquetar.
- **Ruby:** motor unidireccional, SQLite, journal, bloqueo Win32 y CLI, con 97 pruebas; UI GTK3 bloqueada.

**Pendiente:** sincronización bidireccional en todas las implementaciones, reconciliación automática tras una caída, perfiles guardados e historial persistente en interfaces, UI Wails, UI GTK3, empaquetado/instaladores (PyInstaller, NSIS, etc.), implementaciones C# y Delphi, y benchmarks comparativos.

**Bloqueado por toolchain:** C# (falta .NET SDK 10), Delphi (falta RAD Studio/Delphi y licencia), UI Wails (falta `wails3`), UI GTK3 (faltan gem `gtk3` y runtime GTK3).

**Sin verificar:** exFAT físico, desconexión física durante una operación, corte de energía, disco realmente lleno, rutas > MAX_PATH, equipo limpio sin Visual Studio, alta resolución y tema oscuro.

## Documentación relacionada

Sitio publicado: **https://isidrolv.github.io/folder-sync-lab/**

- [Diseño aprobado](docs/superpowers/specs/2026-11-16-folder-sync-design.md)
- [Plan maestro](docs/superpowers/plans/2026-11-16-folder-sync-implementation-plan.md)
- [Plan C# + WPF](docs/superpowers/plans/csharp-wpf-implementation-plan.md)
- [Plan Go + Wails](docs/superpowers/plans/go-wails-implementation-plan.md)
- [Plan Python + PySide6](docs/superpowers/plans/python-pyside-implementation-plan.md)
- [Plan Ruby + GTK3](docs/superpowers/plans/ruby-gtk-implementation-plan.md)
- [Plan Delphi + VCL](docs/superpowers/plans/delphi-vcl-implementation-plan.md)
- [Bitácora y decisiones](docs/progress.md)
- [Herramientas detectadas](docs/toolchains.md)
- [Matriz de compilación](docs/windows-build-matrix.md)

El sitio se genera con MkDocs y el tema Material a partir de `mkdocs.yml` y la carpeta `docs/` (ignorada la salida `site/`):

```powershell
pip install -r requirements-docs.txt
mkdocs build --strict
mkdocs gh-deploy
```
