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

!!! note "Alcance real a 2026-12-31"

    Solo Rust es una aplicación de escritorio completa y verificada. Go, Python y Ruby tienen motor unidireccional, SQLite, journal, bloqueo Win32 y CLI probados con carpetas temporales NTFS; Python además tiene UI PySide6 validada en modo headless. Ninguno implementa aún bidireccional ni reconciliación automática tras caída, y C# y Delphi siguen bloqueados por toolchain.

!!! warning "No es un sustituto de una copia de seguridad"

    Prueba siempre primero con carpetas de prueba. Las versiones de seguridad ayudan a recuperar sobrescrituras, pero no protegen contra pérdida física del disco.

## Principios de seguridad

- **Unidireccional por defecto.** La copia va del origen al destino. La bidireccional es opcional y hoy está bloqueada de forma explícita hasta existir historial y detección de conflictos.
- **Nunca se propagan eliminaciones.** Un archivo que solo existe en el destino se conserva, siempre.
- **El destino nunca se trunca.** Cada copia se escribe en un temporal del mismo volumen, se verifica con SHA-256 y se publica con un renombrado.
- **Las versiones anteriores se conservan** en `.folder-sync-lab\versions` dentro del destino.
- **El análisis no escribe nada.** Solo lee, calcula hashes y devuelve un plan.
- **Un bloqueo entre procesos** impide que dos instancias trabajen a la vez.
- **Cada operación se registra antes de publicar**, para poder detectar una ejecución interrumpida.

## La aplicación en marcha

![Dashboard tras analizar las carpetas](screenshots/dashboard-analisis.png)

![Dashboard con la sincronización completada](screenshots/dashboard-sincronizado.png)

## Estado verificado

Fecha de la última verificación: **2026-12-31**.

| Implementación | Verificación | Resultado |
| --- | --- | --- |
| Rust + Tauri | `cargo fmt`, `cargo clippy --locked`, `cargo test --workspace --locked`, build release limpio y arranque de ventana | **99 pruebas**, 0 fallos; ejecutable de 10,7 MB abre **Folder Sync Lab** |
| Go | `gofmt`, `go vet`, `go test ./... -count=1`, `go build` | **124 pruebas** en 10 paquetes; binario de 10 949 632 bytes; UI Wails no implementada |
| Python | `pytest` en `.venv` con PySide6 y `QT_QPA_PLATFORM=offscreen` | **98 passed, 0 skipped**; UI headless validada |
| Ruby | `bundle exec rake test` | **97 runs, 567 assertions, 0 failures**; UI GTK3 bloqueada |
| C# / Delphi | Sin toolchain | Planes escritos; compilación y pruebas no ejecutadas |

### Compilar y ejecutar la versión Rust

```powershell
cd implementations/rust-tauri
cargo build --release --locked -p folder-sync-lab-desktop
.\target\release\folder-sync-lab.exe
```

El frontend es HTML, CSS y JavaScript estático en `implementations/rust-tauri/dist/`; no necesita Node ni empaquetador.

### Otros ports

```powershell
# Go: motor + CLI
cd implementations/go-wails
go test ./... -count=1
go run ./cmd/folder-sync-lab analyze C:\ruta\A C:\ruta\B

# Python: motor + CLI + UI PySide6
cd implementations/python-pyside
.\.venv\Scripts\python.exe -m folder_sync sync C:\ruta\A C:\ruta\B
.\.venv\Scripts\python.exe -m folder_sync.ui

# Ruby: motor + CLI
cd implementations/ruby-gtk
bundle exec rake test
ruby bin/folder-sync-lab analyze C:\ruta\A C:\ruta\B
```

## Estado del proyecto

**Listo y verificado:** flujo unidireccional completo en Rust de escritorio; motores unidireccionales con SQLite, journal, bloqueo Win32 y CLI en Go, Python y Ruby; UI PySide6 mínima validada headless.

**Pendiente:** sincronización bidireccional en todas las implementaciones, reconciliación automática tras una caída, perfiles e historial persistente en interfaces, UI Wails, UI GTK3, empaquetado/instaladores, implementaciones C# y Delphi, y benchmarks comparativos.

**Bloqueado por toolchain:** C# (falta .NET SDK 10), Delphi (falta RAD Studio/licencia), UI Wails (falta `wails3`), UI GTK3 (faltan gem `gtk3` y runtime GTK3).

**Sin verificar:** exFAT físico, desconexión física durante una operación, corte de energía, disco realmente lleno, rutas > MAX_PATH, equipo limpio sin Visual Studio, alta resolución y tema oscuro.

## Documentación

- [Bitácora y decisiones](progress.md)
- [Diseño aprobado](superpowers/specs/2026-11-16-folder-sync-design.md)
- [Plan maestro](superpowers/plans/2026-11-16-folder-sync-implementation-plan.md)
- [Plan C# + WPF](superpowers/plans/csharp-wpf-implementation-plan.md)
- [Plan Go + Wails](superpowers/plans/go-wails-implementation-plan.md)
- [Plan Python + PySide6](superpowers/plans/python-pyside-implementation-plan.md)
- [Plan Ruby + GTK3](superpowers/plans/ruby-gtk-implementation-plan.md)
- [Plan Delphi + VCL](superpowers/plans/delphi-vcl-implementation-plan.md)
- [Herramientas detectadas](toolchains.md)
- [Matriz de compilación](windows-build-matrix.md)
- [Repositorio en GitHub](https://github.com/isidrolv/folder-sync-lab)

### Publicar esta documentación

```powershell
pip install -r requirements-docs.txt
mkdocs serve
mkdocs build --strict
mkdocs gh-deploy
```
