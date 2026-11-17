# Datos y escenarios de prueba

`../spec/scenarios/` contiene snapshots sintéticos, no archivos del usuario. Su contrato se valida con JSON Schema 2020-12 y con los tipos Rust. Los estados `planned` son requisitos futuros y NO son pruebas de comportamiento aprobadas; actualmente corresponden a bidireccional (tarea 8). Las pruebas activas deben comparar todas las operaciones y bytes con resultados literales.

No crear archivos bajo letras de discos personales por defecto. Los próximos tests de I/O deberán usar carpetas temporales exclusivas y limpiar solo rutas creadas por la prueba. Hashes repetidos de los escenarios representan valores sintéticos; las pruebas del scanner usarán SHA-256 real.

Rutas relativas JSON usan `/`. Fechas usan segundos Unix en `modified_time` (i64, pueden ser negativos) y una fracción no negativa `modified_time_subsec_nanos` en 0..999999999; el campo fraccionario es opcional y por defecto 0 en fixtures anteriores. Bytes son enteros sin signo de 64 bits. Los ports con JavaScript no deben convertir tamaños superiores a Number.MAX_SAFE_INTEGER sin pérdida: el frontend deberá usar un formato de transporte decimal seguro antes de incorporar eventos; el contrato del motor conserva enteros exactos.
