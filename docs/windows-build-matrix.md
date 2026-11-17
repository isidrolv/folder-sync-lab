# Matriz de compilación Windows 11 x64

Fecha de auditoría: 2026-11-16. Esta matriz distingue prerrequisitos, pruebas y aplicaciones completas.

| Versión | Entorno | Pruebas | Build desktop / distribución | Próxima acción |
| --- | --- | --- | --- | --- |
| Rust + Tauri | Prerrequisitos detectados y enlace MSVC/SQLite comprobado; ejecutable de release generado y arrancado | 101 pruebas aprobadas; formato y Clippy correctos | Ejecutable funcional verificado a mano (análisis + copia real). Instalador NSIS y tema oscuro no implementados | Recuperación tras caída, perfiles/historial, después los otros ports |
| C# + WPF | .NET no encontrado en alcance revisado | No ejecutadas | Bloqueado | Autorizar/proporcionar SDK .NET |
| Go + Wails | Go listo, Wails no encontrado | No ejecutadas | Bloqueado | Dependencia Wails local o instalación autorizada |
| Python + PySide6 | Python listo, PySide6 ausente | No ejecutadas | Bloqueado | Validar wheel compatible en entorno virtual |
| Ruby + GTK3 | Ruby/GTK no encontrados | No ejecutadas | Bloqueado | Proporcionar/autorizar RubyInstaller y GTK |
| Delphi + VCL | Compilador no encontrado | No ejecutadas | Bloqueado | Indicar toolchain Delphi y licencia disponible |

## Comandos de verificación previstos

Desde `implementations/rust-tauri`: `cargo test --workspace`, `cargo fmt --check`, `cargo clippy --workspace --all-targets -- -D warnings`; con frontend creado, `npm test -- --run`, `npm run build` y CLI Tauri local mediante script npm.

Los comandos definitivos de los otros ports se fijan tras validar su toolchain: `dotnet test`, `go test ./...`, `python -m pytest`, `bundle exec rake test`, runner DUnitX Win64. No son evidencia de ejecución.

## Límites

No se instaló software ni se alteró PATH/registro. No se ha ensayado exFAT, extracción física, equipo limpio, firma de instaladores ni build de las seis aplicaciones. Las dependencias locales del proyecto se resolverán mediante gestores normales solo al crear el componente que las necesita; no equivalen a instalar toolchains globales.
