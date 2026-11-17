# Auditoría de herramientas Windows

Consulta: 2026-11-16. No se instalaron herramientas globales. Ausente en PATH/ubicaciones comprobadas no significa inexistente en todo el equipo. No se inspeccionaron licencias ni secretos.

| Componente | Evidencia observada | Estado |
| --- | --- | --- |
| Rust/Cargo | rustc y cargo 1.99.1, host x86_64-pc-windows-msvc | Disponibles |
| MSVC | vswhere encuentra Visual Studio 2022 Community con VC.Tools.x86.x64 | Instalado; prueba de enlace pendiente |
| Windows SDK | Include/10.0.26100.0 | Instalado |
| WebView2 | Registro: Runtime 157.0.4341.46 | Instalado; arranque Tauri pendiente |
| Node/npm | 26.13.0 / 11.20.0 | Disponibles |
| .NET | Sin dotnet en PATH ni Program Files/dotnet | No encontrado en alcance revisado |
| Go | go1.26.5 windows/amd64 | Disponible |
| Wails | Sin comando en PATH | No encontrado |
| Python | 3.15.2 | Disponible |
| PySide6 | python -m pip show PySide6: no encontrado | Falta en este intérprete; compatibilidad del wheel pendiente |
| Ruby/Bundler/GTK | Sin ruby/bundle/ridk en PATH; no Ruby33/34-x64 | No encontrado en alcance revisado |
| Delphi | Sin dcc64/dcc32/bds; sin Studio en ubicaciones habituales de Embarcadero | No encontrado; licencia no inspeccionada |

## Versiones y documentación consultadas

- Tauri v2: https://v2.tauri.app/start/prerequisites/ — exige MSVC y WebView2 en Windows. CLI estable publicada en npm al consultar: 2.12.5. Usar dependencias locales al proyecto, nunca instalación CLI global automática.
- Vite estable publicado: 8.3.8; Node requerido ^20.19.0 o >=22.12.0, compatible con Node 26 instalado. React publicado: 19.3.1. Se fijarán versiones exactas y lockfiles al construir el frontend.
- Wails v2: https://v2.wails.io/docs/gettingstarted/installation/ (HTTP 200). La URL sin v2.wails.io devolvió 404. Selección patch y requisitos detallados pendientes antes del port; no instalar Wails global automáticamente.
- WPF: https://learn.microsoft.com/en-us/dotnet/desktop/wpf/overview/ (HTTP 200). Elegir SDK .NET estable soportado cuando se autorice instalarlo; sin SDK no se promete build.
- PySide6: https://doc.qt.io/qtforpython-6/gettingstarted.html (HTTP 200). Verificar soporte para Python 3.15 antes de instalar; no degradar Python del sistema.
- Ruby-GNOME: https://ruby-gnome.github.io/ (HTTP 200). Validar RubyInstaller/MSYS2, GTK3 y distribución de DLLs en la tarea de Ruby.
- Delphi VCL: https://docwiki.embarcadero.com/RADStudio/en/VCL_Overview devolvió HTTP 403; requisitos y versión quedan sin verificar, no se inventa compatibilidad.

Las versiones de los ports aún sin toolchain se fijan en sus planes específicos. No cambiar ninguna de las seis tecnologías por un bloqueo de instalación.
