# Auditoría de herramientas Windows

Consulta: **2026-12-31** (sustituye a la auditoría del 2026-11-16). No se instalaron herramientas globales. Ausente en PATH/ubicaciones comprobadas no significa inexistente en todo el equipo. No se inspeccionaron licencias ni secretos.

| Componente | Evidencia observada | Estado |
| --- | --- | --- |
| Rust/Cargo | rustc y cargo 1.99.1, host x86_64-pc-windows-msvc | Disponibles |
| MSVC | Visual Studio 2022 Community con VC.Tools.x86.x64 (auditoría 2026-11-16); enlace real verificado por la suite Rust | Instalado |
| Windows SDK | Include/10.0.26100.0 | Instalado |
| WebView2 | Runtime 157.0.4341.46 | Instalado |
| Node/npm | 26.13.0 / 11.20.0 | Disponibles |
| .NET | Sin `dotnet` en PATH ni en `C:\Program Files\dotnet` | No encontrado en alcance revisado |
| Go | go1.26.5 windows/amd64 | Disponible |
| Wails CLI | Sin `wails3` en PATH ni en `%USERPROFILE%\go\bin` | No encontrado |
| Python | 3.15.2; pip disponible; pytest 9.2.0 | Disponible |
| PySide6 | `python -c "import PySide6"` falla: módulo no encontrado | Ausente |
| Ruby | ruby 4.0.6 (2026-07-14) x64-mingw-ucrt (scoop); bundler 4.1.1, minitest 6.0.6, rake 13.4.2, sqlite3 2.9.6 | Disponible |
| GTK3 / gem gtk3 | `require 'gtk3'` falla: cannot load such file | Ausente |
| Delphi | Sin `dcc64`, `dcc32`, `bds` ni `msbuild`; sin RAD Studio en ubicaciones habituales | No encontrado; licencia no verificada |
| GitHub CLI | `gh` autenticado como isidrolv con scope `repo` | Disponible |

## Decisiones del plan por port

- **Rust + Tauri:** referencia funcional; toolchain completo y verificado.
- **C# + WPF:** plan escrito en `docs/superpowers/plans/csharp-wpf-implementation-plan.md`; compilación y pruebas bloqueadas por ausencia de .NET SDK 10.
- **Go + Wails:** motor/CLI y pruebas nativas con Go 1.26.5; UI Wails depende de `wails3`, ausente en el entorno base. Cualquier instalación local temporal debe documentarse en el README del port.
- **Python + PySide6:** motor/CLI y pruebas nativas con Python 3.15.2; UI PySide6 bloqueada mientras el paquete no esté disponible en un entorno virtual local.
- **Ruby + GTK3:** motor/CLI y pruebas nativas con Ruby 4.0.6 y sqlite3; UI GTK3 bloqueada por ausencia del gem y de GTK3.
- **Delphi + VCL:** plan escrito en `docs/superpowers/plans/delphi-vcl-implementation-plan.md`; compilación y pruebas bloqueadas por ausencia de RAD Studio/Delphi y licencia.

## Referencias oficiales consultadas

- Tauri v2: https://v2.tauri.app/start/prerequisites/
- Wails v3: https://v3.wails.io/ (el CLI se instala con `go install github.com/wailsapp/wails/v3/cmd/wails3@v3.1.0`)
- WPF: https://learn.microsoft.com/en-us/dotnet/desktop/wpf/overview/
- PySide6: https://doc.qt.io/qtforpython-6/gettingstarted.html
- Ruby-GNOME: https://ruby-gnome.github.io/
- MkDocs Material: https://squidfunk.github.io/mkdocs-material/
- Delphi VCL: https://docwiki.embarcadero.com/RADStudio/en/VCL_Overview

Las versiones de los ports sin toolchain se fijan en sus planes específicos. No se cambia ninguna de las seis tecnologías por un bloqueo de instalación.
