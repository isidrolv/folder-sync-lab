# Folder Sync Lab

Sincronizador de carpetas para Windows con interfaz de escritorio, construido seis veces en seis tecnologías para comparar aproximaciones y aprender cada ecosistema.

El producto de un vistazo: eliges una carpeta de origen y otra de destino, la aplicación las analiza y te muestra **qué va a copiar y qué va a reemplazar antes de tocar nada**. Después copias con verificación de contenido, sin eliminar nunca los archivos que solo existen en el destino.

| | Versión | Lenguaje | Interfaz | Estado |
| --- | --- | --- | --- | --- |
| 1 | **Rust** | Rust 1.99 | Tauri 2 + WebView2 | **Funcional** — ejecutable entregado |
| 2 | C# | .NET 10 / C# 14 | WPF | Planificada |
| 3 | Go | Go 1.26 | Wails 3 + WebView2 | Planificada |
| 4 | Python | Python 3.10–3.15 | PySide6 / Qt 6 | Planificada |
| 5 | Ruby | Ruby 4.x (RubyInstaller) | GTK3 / Ruby-GNOME | Planificada |
| 6 | Delphi | Object Pascal | VCL | Planificada |

Las seis versiones comparten la misma especificación funcional, los mismos escenarios de prueba en JSON (`spec/scenarios/`) y las mismas reglas de seguridad. Ninguna comparte código con las demás: cada una implementa el motor por completo, para poder comparar de verdad.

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

El proyecto usará `net10.0-windows` con `<UseWPF>true</UseWPF>`, que incluye el runtime de Windows Desktop. Comandos previstos:

```powershell
cd implementations/csharp-wpf
dotnet restore
dotnet build -c Release
dotnet test
dotnet publish -c Release -r win-x64 --self-contained true
```

Estado: **planificada**. La carpeta todavía no existe.

---

### 3. Go + Wails 3

Requiere: **Go 1.26+** y el **CLI de Wails v3**.

| Requisito | Versión comprobada |
| --- | --- |
| Go | 1.26.5 (el módulo de Wails 3.1.0 pide `go 1.26.0`) |
| Wails CLI | v3.1.0 |
| WebView2 | 157.0.4341.46 |

```powershell
winget install GoLang.Go
# sin winget: instalador en https://go.dev/dl/

# El CLI se instala desde el propio módulo (no hay release npm)
go install github.com/wailsapp/wails/v3/cmd/wails3@v3.1.0

# Comprobar el entorno
wails3 doctor
```

`wails3 doctor` en este equipo informa: WebView2 157.0.4341.46 y `Go WebView2Loader true`, sin problemas. Marca como **no instalados** NSIS y las herramientas de empaquetado MSIX; solo hacen falta para generar instaladores, no para compilar.

```powershell
cd implementations/go-wails
wails3 dev
wails3 build
go test ./...
```

Estado: **planificada**. La carpeta todavía no existe.

---

### 4. Python + PySide6

Requiere: **Python 3.10 a 3.15** y **PySide6 6.12**.

```powershell
winget install Python.Python.3.12
# sin winget: instalador en https://www.python.org/downloads/windows/

# Entorno virtual con la versión exacta de las dependencias
cd implementations/python-pyside
python -m venv .venv
.\.venv\Scripts\Activate.ps1
pip install -r requirements.txt

# Ejecutar
python -m folder_sync.ui

# Pruebas
python -m pytest
```

Sobre PySide6 6.12: la rueda de Windows es `cp310-abi3`, o sea una sola rueda compatible con Python 3.10 hasta 3.15, y el paquete declara `requires-python <3.16,>=3.10`. El Python 3.15.2 de este equipo encaja.

Para distribuir un `.exe` se usará PyInstaller:

```powershell
pip install pyinstaller
pyinstaller --noconfirm --windowed --name FolderSyncLab --collect-all PySide6 src/folder_sync/ui/__main__.py
```

Estado: **planificada**. La carpeta todavía no existe.

---

### 5. Ruby + GTK3

Requiere: **Ruby 4.x con DevKit** (RubyInstaller) y **GTK3** vía MSYS2.

```powershell
# RubyInstaller con DevKit (incluye MSYS2/MinGW)
winget install RubyInstallerTeam.RubyInstallerWithDevkit
# sin winget: instalador "with Devkit" en
# https://rubyinstaller.org/downloads/

# GTK3 y dependencias desde la terminal MSYS2 (mingw64)
pacman -S --needed mingw-w64-x86_64-gtk3
```

Para el terminal MSYS2 de Ruby: abre *MSYS2 MINGW64* desde el menú Inicio o usa `ridk exec pacman -S mingw-w64-x86_64-gtk3`.

```powershell
cd implementations/ruby-gtk
bundle install
bundle exec rake test
bundle exec ruby -Ilib bin/folder-sync-lab
```

El gem `gtk3` publicado va en la versión **4.4.0** (1 de noviembre de 2026), compatible con Ruby 4.0.9-1.

Estado: **planificada**. La carpeta todavía no existe.

---

### 6. Delphi + VCL

Requiere: **RAD Studio 13.2** o superior con la edición de escritorio que incluya Delphi y **DUnitX**.

```pascal
// En Delphi IDE: File > Open Project, luego:
// Project > Options > Delphi Compiler > Target platform = Win64
```

Compilación desde la línea de comandos con `msbuild` o `dcc64`:

```powershell
# Con Visual Studio Build Tools y el generador de RAD Studio
msbuild implementations\delphi-vcl\FolderSyncLab.dproj /p:Configuration=Release /p:Platform=Win64
```

Pruebas con DUnitX desde el IDE, o con el runner de consola:

```powershell
# TTestRunner desde la consola de RAD Studio
implementations\delphi-vcl\bin\Win64\Release\FolderSyncLab.Tests.exe
```

Notas: VCL y el compilador son **comerciales**; hace falta licencia. Embarcadero publica RAD Studio 13.2 / Delphi 13.2, y la descarga se pide en https://www.embarcadero.com/products/delphi. La instalación de RAD Studio no se ha verificado en este equipo: no hay compilador ni licencia disponibles.

Estado: **planificada**. La carpeta todavía no existe.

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
    └── rust-tauri/             Versión funcional
        ├── crates/sync-core/   Motor: reglas, escáner, ejecutor, persistencia
        ├── desktop/            Aplicación Tauri (comandos Rust)
        └── dist/               Frontend HTML/CSS/JS
```

## Comandos de verificación

```powershell
cd implementations/rust-tauri
cargo fmt --all --check
cargo clippy --workspace --all-targets --locked -- -D warnings
cargo test --workspace --locked
cargo build --release --locked -p folder-sync-lab-desktop
```

Estado verificado el 2026-12-31: **99 pruebas aprobadas** (la prueba de exclusión entre procesos lanza procesos hijos que ejecutan `child_probe`; esas ejecuciones anidadas no son pruebas adicionales), formato y Clippy sin avisos. El ejecutable de release (`implementations/rust-tauri/target/release/folder-sync-lab.exe`, 10,7 MB) se compiló desde cero tras limpiar el paquete de escritorio, arranca y abre la ventana **Folder Sync Lab**.

## Estado del proyecto

**Listo:** planificador unidireccional, escáner de carpetas Windows con SHA-256, información de unidades, control de pausa y cancelación, ejecutor con versiones y verificación, registro durable, dashboard de escritorio.

**Pendiente:** sincronización bidireccional, reconciliación tras una caída a mitad de ejecución, perfiles guardados e historial en la interfaz, instaladores, y las cinco versiones restantes.

**Sin verificar:** exFAT, desconexión física durante una operación, corte de energía, equipo limpio sin Visual Studio, alta resolución y tema oscuro.

## Documentación relacionada

Sitio publicado: **https://isidrolv.github.io/folder-sync-lab/**

- [Diseño aprobado](docs/superpowers/specs/2026-11-16-folder-sync-design.md)
- [Plan de implementación](docs/superpowers/plans/2026-11-16-folder-sync-implementation-plan.md)
- [Bitácora y decisiones](docs/progress.md)
- [Herramientas detectadas](docs/toolchains.md)
- [Matriz de compilación](docs/windows-build-matrix.md)

El sitio se genera con MkDocs y el tema Material a partir de `mkdocs.yml` y la carpeta `docs/` (ignorada la salida `site/`):

```powershell
pip install -r requirements-docs.txt
mkdocs build --strict
mkdocs gh-deploy
```
