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

- `cargo fmt --all --check`: sin cambios pendientes.
- `cargo clippy --workspace --all-targets --locked -- -D warnings`: sin avisos.
- `cargo test --workspace --locked`: **99 pruebas aprobadas**, 0 fallos.
- `cargo build --release --locked -p folder-sync-lab-desktop`: ejecutable de release en `implementations/rust-tauri/target/release/folder-sync-lab.exe` (10,7 MB), arranca y abre la ventana **Folder Sync Lab**.

### Compilar y ejecutar la versión Rust

```powershell
cd implementations/rust-tauri
cargo build --release --locked -p folder-sync-lab-desktop
.\target\release\folder-sync-lab.exe
```

El frontend es HTML, CSS y JavaScript estático en `implementations/rust-tauri/dist/`; no necesita Node ni empaquetador.

## Estado del proyecto

**Listo:** planificador unidireccional, escáner de carpetas Windows con SHA-256, información de unidades, control de pausa y cancelación, ejecutor con versiones y verificación, registro durable, dashboard de escritorio.

**Pendiente:** sincronización bidireccional, reconciliación tras una caída a mitad de ejecución, perfiles guardados e historial en la interfaz, instaladores, y las cinco versiones restantes.

**Sin verificar:** exFAT, desconexión física durante una operación, corte de energía, equipo limpio sin Visual Studio, alta resolución y tema oscuro.

## Documentación

- [Bitácora y decisiones](progress.md)
- [Diseño aprobado](superpowers/specs/2026-11-16-folder-sync-design.md)
- [Plan de implementación](superpowers/plans/2026-11-16-folder-sync-implementation-plan.md)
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
