# Folder Sync Lab

Seis implementaciones Windows de un sincronizador de carpetas: Rust/Tauri, C#/WPF, Go/Wails, Python/PySide6, Ruby/GTK3 y Delphi/VCL.

## Estado actual

Existe una **aplicación de escritorio Windows funcional** en `implementations/rust-tauri`:

- Elige origen y destino, analiza ambas carpetas y muestra el plan antes de copiar.
- Dashboard con archivos analizados, pendientes, a reemplazar, bytes a transferir, datos de cada unidad (sistema de archivos, total, ocupado, disponible) y tabla de archivos con filtro por estado.
- Copia verificada por SHA-256, conserva la versión anterior de cada archivo reemplazado y nunca elimina archivos que solo existen en el destino.
- Progreso por archivo, cancelación y registro de errores visibles.

El ejecutable está en:

```
implementations/rust-tauri/target/release/folder-sync-lab.exe
```

## Cómo probarlo

1. Crea dos carpetas de prueba, por ejemplo `C:\Pruebas\origen` y `C:\Pruebas\destino`.
2. Copia algunos archivos en `origen` y deja también un archivo solo en `destino`.
3. Ejecuta `folder-sync-lab.exe`, pulsa **Examinar…** en cada campo, elige las carpetas y pulsa **Analizar**.
4. Revisa el resumen y la lista, y pulsa **Sincronizar**.
5. Comprueba en `destino` que los archivos nuevos están, que el archivo exclusivo de `destino` sigue ahí y que `.folder-sync-lab\versions` guarda las versiones anteriores.

**Empieza siempre con carpetas de prueba.** Esta versión no propaga eliminaciones, pero todavía no es un sustituto de una copia de seguridad: revisa el contenido tras la primera sincronización.

### Regenerar el ejecutable

Desde `implementations/rust-tauri`:

```powershell
cargo build --release -p folder-sync-lab-desktop
```

## Ejecutar las pruebas

Requisito comprobado: Rust 1.99.1 con host MSVC en Windows 11 x64; MSVC y Windows SDK instalados.

```powershell
cargo test --workspace
cargo fmt --all --check
cargo clippy --workspace --all-targets -- -D warnings
```

Última verificación: **101 pruebas aprobadas**, formato y Clippy sin avisos.

## Qué falta

- Sincronización bidireccional: hoy se bloquea con un mensaje explícito hasta tener historial y conflictos.
- Recuperación tras una caída a mitad de una ejecución (el diario ya registra las operaciones, pero no hay reconciliador).
- Perfiles guardados e historial consultable; hoy cada sesión usa un perfil temporal.
- Las otras cinco versiones (C#, Go, Python, Ruby, Delphi) todavía no existen.
- La interfaz no tiene tema oscuro, ni alta resolución verificada, ni instalación NSIS.

## Documentación

- [Diseño aprobado](docs/superpowers/specs/2026-11-16-folder-sync-design.md)
- [Plan de implementación](docs/superpowers/plans/2026-11-16-folder-sync-implementation-plan.md)
- [Progreso y decisiones](docs/progress.md)
- [Herramientas detectadas](docs/toolchains.md)
- [Matriz de compilación](docs/windows-build-matrix.md)
- [Capturas del dashboard](docs/screenshots/)
