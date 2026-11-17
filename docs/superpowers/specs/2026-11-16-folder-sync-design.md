# Folder Sync Lab — diseño común de seis aplicaciones Windows

Estado: diseño aprobado por el usuario el 2026-11-16. El usuario pidió guardar el plan para revisarlo por su cuenta antes de implementar.
Fecha: 2026-11-16.
Nombre de trabajo: Folder Sync Lab (modificable; no es una marca elegida por el usuario).

## 1. Intención y decisiones confirmadas

Crear una aplicación de escritorio para sincronizar carpetas entre discos en Windows. El usuario quiere progreso visible y un dashboard minimalista y práctico, con unidades, capacidad total, espacio usado y libre, archivos y carpetas previstos, avance y estados.

Implementar la misma solución en seis tecnologías. El usuario domina C#, Delphi, Python y Go y desea aprender Rust; también conoce JavaScript/TypeScript y tiene interés en Ruby. La conversación comenzó con Ruby y confirmó expresamente añadir Delphi con VCL a las otras cinco versiones.

Versiones confirmadas:

| Versión | Motor | Interfaz |
| --- | --- | --- |
| Rust | Rust | Tauri + TypeScript |
| C# | C# / .NET | WPF |
| Go | Go | Wails + TypeScript |
| Python | Python | PySide6 |
| Ruby | Ruby | GTK3 / Ruby-GNOME |
| Delphi | Object Pascal | VCL |

Unidireccional por defecto y bidireccional habilitable. Windows es la única plataforma requerida por ahora. Las seis entregas forman parte del alcance; la secuencia no elimina ninguna.

## 2. Enfoques considerados y recomendación

1. **Seis motores independientes con una especificación común (propuesta recomendada).** Permite aprender cada ecosistema y comparar soluciones completas. Exige implementar y verificar seis veces las reglas de seguridad.
2. **Motor Rust compartido y seis interfaces.** Reduce duplicación, pero compara sobre todo interfaces y añade integración entre lenguajes; no cumple tan bien la intención de implementar la solución en cada lenguaje.
3. **Seis aplicaciones simultáneas sin referencia previa.** Acelera exploración inicial, pero multiplica decisiones incompatibles y errores; no recomendado.

Se propone el primer enfoque y entregas sucesivas: Rust, C#, Go, Python, Ruby y Delphi. Es una propuesta del asistente, no una decisión ya aprobada por el usuario. Rust define la primera implementación de referencia; los escenarios compartidos, no su código, definen la conformidad.

## 3. Alcance y límites de la primera versión completa

Incluye selección de carpetas, perfiles guardados, análisis sin modificaciones, vista previa, sincronización unidireccional y bidireccional, progreso real, pausa, cancelación, recuperación segura ante fallos y registro de ejecución.

Primero se valida una entrega unidireccional; la versión completa incluye posteriormente bidireccional con estado persistente y conflictos. No se presentará la primera entrega como cumplimiento del alcance completo.

Límites propuestos:

- Windows 11 x64 como objetivo inicial propuesto, coincidente con el equipo local comprobado (Windows 11 de 64 bits, build 26300). Windows 10, ARM64 y x86 no se prometen sin una matriz de compatibilidad adicional. Es una decisión técnica propuesta, no una restricción solicitada por el usuario.
- Carpetas locales en discos fijos o extraíbles de Windows, inicialmente NTFS y exFAT. Soporte para otras configuraciones solo tras pruebas específicas.
- Archivos regulares y directorios, incluidos archivos de cero bytes y directorios vacíos. Archivos ocultos y de sistema se incluyen si hay permisos; los inaccesibles se reportan, no se ignoran silenciosamente.
- Una ejecución activa por aplicación; varios perfiles, cada uno con un par de carpetas. No ejecutar distintas versiones sobre el mismo par a la vez: son implementaciones alternativas, no coordinadores distribuidos.
- Copia del contenido y conservación de la fecha de modificación cuando el sistema de archivos lo permita. No prometer equivalencia de ACL, propietarios, flujos alternativos NTFS, atributos especiales o metadatos extendidos.
- Sin propagación automática de eliminaciones en ninguna dirección. Un modo espejo destructivo queda fuera de esta versión.
- Sin sincronización en red, nube, programación automática, vigilancia en tiempo real, VSS, copia de bloques diferenciales o continuación de archivos parciales entre reinicios.
- No seguir enlaces simbólicos, junctions ni otros puntos de reanálisis; mostrarlos como no compatibles. Archivos EFS y placeholders de nube también quedan fuera. No habilitar privilegios administrativos automáticamente.

El producto no es un sustituto de un respaldo independiente. Las versiones de seguridad ayudan a recuperar sobrescrituras, pero no protegen contra pérdida física del disco.

## 4. Seguridad y validación previa

Rechazar origen y destino iguales o anidados entre sí tras normalización e identificación real de rutas. Verificar también enlaces y componentes de ruta que puedan redirigir el acceso. No confiar solo en comparar prefijos de texto ni en las letras de unidad.

Guardar identidad de volumen y ruta para detectar una unidad extraíble distinta montada bajo la misma letra. Si cambia la identidad o no está disponible, bloquear la ejecución y pedir revisar el perfil; no reinicializar el historial automáticamente.

El análisis solo lee y crea el plan en memoria/base de datos local de la aplicación: no modifica las carpetas seleccionadas. Antes de ejecutar se muestran copias, reemplazos, elementos no compatibles y errores.

Comprobar espacio libre de cada destino. Las estimaciones consideran archivos temporales y versiones retenidas; se vuelve a consultar durante la operación. No prometer suficiencia absoluta porque otros procesos pueden consumir espacio.

No truncar archivos de destino para copiarlos. Cada escritura usa un temporal único en el mismo volumen de destino. Antes de publicar el resultado se verifica su contenido y que el destino no haya cambiado desde el análisis. Si existía un archivo, conservar una versión anterior y usar una operación de reemplazo apropiada al sistema de archivos; nunca emular un reemplazo seguro borrando primero el original. Si el entorno no permite realizarlo con garantías, reportar error.

Las áreas internas se reservan como `.folder-sync-lab` en las raíces que reciban escrituras, se excluyen del recorrido y se crean únicamente al ejecutar. Si ese nombre ya existe sin la identidad de la aplicación, bloquear en lugar de apropiarse del contenido. Alojan versiones y recuperación; los temporales de publicación se crean junto al destino con nombres exclusivos y se identifican en el registro de recuperación.

No borrar automáticamente versiones retenidas en esta versión; mostrar su consumo y permitir abrir su ubicación. Los restos temporales se recuperan o limpian solo si el registro demuestra que pertenecen a la aplicación. No eliminar archivos desconocidos por coincidir con un patrón.

## 5. Detección de cambios y reglas comunes

### Comparación

SHA-256 por streaming como referencia de igualdad de contenido; tamaño y fechas ayudan a describir los archivos, pero una coincidencia de fecha y tamaño no prueba igualdad. Para esta primera versión se prioriza corrección y se calcula el hash de los archivos regulares necesarios para clasificar cambios, incluidos los de igual tamaño. No introducir cachés que puedan ocultar cambios hasta diseñar y probar sus garantías.

El análisis puede tardar y leer ambas unidades completas. Mostrar esta fase explícitamente y permitir cancelarla. Comprobar metadatos antes y después de leer; si el archivo cambia, invalidar ese elemento y pedir reanálisis. Revalidar entradas antes de copiar y verificar el contenido copiado contra el hash esperado. Esto reduce carreras, pero no constituye una instantánea de archivos abiertos: no prometer consistencia de bases de datos o archivos modificados continuamente.

### Unidireccional A → B

- Solo en A: crear en B.
- Igual contenido: omitir y contabilizar como sin cambios.
- Diferente contenido en la misma ruta: proponer reemplazar B por A, aunque B tenga una fecha posterior; A es la autoridad elegida. Debe aparecer en la vista previa y conservar versión de B al ejecutar.
- Solo en B: conservar, sin borrar ni copiar de regreso.
- Colisión archivo/directorio, ruta no representable, colisión de nombres o archivo inaccesible: bloquear ese elemento y explicar la causa; no resolver destructivamente.

### Bidireccional A ↔ B

Usar un estado base persistente por perfil: ruta relativa, presencia y hashes de la última coincidencia confirmada en ambos lados. La fecha más reciente nunca resuelve un conflicto por sí sola.

- Primer análisis sin base: si solo existe en un lado, proponer copia al otro; si son iguales, registrar coincidencia al confirmar la ejecución; si difieren, conflicto.
- Con base: cambio en un solo lado y otro lado sin cambios, propagar el cambio.
- Cambios en ambos lados con el mismo resultado: registrar coincidencia, sin sobrescritura innecesaria.
- Cambios distintos en ambos lados: conflicto, dejar ambos originales intactos hasta elección explícita de A o B, o ignorar ese elemento. Elegir un lado implica conservar la versión reemplazada del otro.
- Desaparición de un archivo previamente sincronizado: estado «eliminado en un lado», sin propagar borrado ni restaurar automáticamente. Permitir restaurar desde el lado existente o dejar pendiente. Un archivo eliminado en ambos lados se registra como ausente sin efectuar escrituras.
- Renombrados se tratan como rutas nuevas y ausencias; no se infieren movimientos ni se elimina la ruta anterior automáticamente.

Actualizar la base de una ruta solo cuando ambos lados hayan quedado iguales y verificados o se confirme su ausencia en ambos. Un error, cancelación o conflicto no debe convertir estados distintos en una base supuestamente sincronizada. Las decisiones manuales modifican el plan; revalidarlas antes de ejecutar.

## 6. Ejecución, pausa y recuperación

Estados generales: inactivo → analizando → listo para confirmar → ejecutando → verificando/finalizando → completado, completado con incidencias, cancelado o fallido. La fase de verificación de cada archivo puede estar intercalada con las copias.

Estados por elemento: pendiente, sin cambios, copiando, verificando, completado, conflicto, no compatible, error o cancelado. Directorios y elementos sin bytes transferibles tienen estados, no porcentajes ficticios.

Motor fuera del hilo de interfaz; mensajes de progreso limitados en frecuencia y listas virtualizadas o paginadas. Copia por bloques con memoria acotada, sin cargar archivos completos. Una transferencia activa por defecto; optimizar concurrencia solo después de medir.

Pausa cooperativa entre bloques de copia, sin publicar temporales incompletos. Si un archivo cambia durante la pausa o la transferencia, invalidar la copia y reportarlo. Cancelar deja los originales intactos, retira únicamente temporales propios cuando sea seguro y conserva resultados ya confirmados. Cancelación no significa deshacer toda la ejecución.

Registrar por adelantado las operaciones de publicación/reemplazo y su avance. Tras una caída, reconciliar el registro, temporales, versiones y archivos finales antes de aceptar otra ejecución del perfil. No declarar éxito ni actualizar la base hasta confirmar el resultado. Una nueva ejecución reanaliza y reinicia archivos incompletos, no continúa desde un offset.

Modelo de fallos propuesto: garantizar mediante pruebas la recuperación ante terminación del proceso y errores de E/S detectables, incluida desconexión en la medida en que el dispositivo siga siendo legible al reconectarse. Usar escrituras sincronizadas y flush apropiados antes de registrar confirmaciones, pero no prometer integridad absoluta ante corte de energía, cachés de hardware que ignoren flush, extracción física o corrupción del sistema de archivos. Ante un estado ambiguo tras reconexión, bloquear nuevas escrituras y mostrar recuperación requerida, conservando los artefactos disponibles. La persistencia se prueba con fallos inyectados; cortes físicos quedan como validación específica adicional, no como garantía implícita.

Errores por permisos, bloqueo, desconexión, falta de espacio o contenido cambiante se reportan con ruta y causa. Continuar con elementos independientes cuando sea seguro; una desconexión o pérdida de validez del destino detiene la ejecución. No concluir «completado» si quedan errores o conflictos.

## 7. Dashboard: contrato funcional, no diseño visual definitivo

Todas las interfaces presentan la misma jerarquía de información, adaptada al toolkit:

1. Perfil, carpetas A/B y dirección claramente visible; A → B por defecto.
2. Identidad de las unidades y espacio total, ocupado y libre; actualización periódica durante la ejecución.
3. Resumen del análisis: nuevos, distintos, iguales, conflictos, errores y bytes previstos por dirección.
4. Progreso global por bytes y contador de archivos por separado; velocidad y tiempo estimado solo cuando haya datos suficientes.
5. Lista con ruta relativa, dirección, tamaño, acción, progreso individual, estado y detalle del error; filtros y agrupación por carpetas.
6. Acciones analizar, confirmar/iniciar, pausar/reanudar y cancelar; controles deshabilitados cuando su acción no sea válida.
7. Resumen final e historial consultable con incidencias, versiones retenidas y registro de la operación.

Durante análisis se muestra actividad y conteos sin inventar un porcentaje. La copia tiene porcentaje por bytes previstos; la verificación/finalización se identifica aparte y el trabajo no aparece completado mientras siga pendiente. Para cero bytes se usa un estado explícito. Velocidad de copia excluye pausas; ETA es aproximada y no debe confundirse con una garantía sobre la verificación pendiente.

Minimalismo significa datos relevantes y errores visibles, no eliminar información necesaria. No usar color como único indicador. Navegación con teclado, textos legibles y detalles desplegables. El aspecto visual y su boceto se revisarán antes de implementar la interfaz; este documento fija comportamiento, no una identidad estética todavía no elegida.

## 8. Arquitectura y persistencia

Un repositorio propuesto con `spec/` y `fixtures/` compartidos y seis carpetas de implementaciones. El diseño vive en `docs/superpowers/specs/`. Las pruebas nunca utilizarán datos personales ni discos reales por defecto.

Cada aplicación separa dominio/reglas, acceso a archivos, ejecución/recuperación, persistencia e interfaz. Los componentes gráficos no deciden qué archivo sobrescribir.

SQLite local por implementación, debajo de `%LOCALAPPDATA%`, para perfiles, base bidireccional, ejecuciones y registro de recuperación. No compartir una base mutable entre seis procesos o lenguajes. Versionar esquema y definir contratos JSON de escenarios y resultados para pruebas equivalentes. Las seis aplicaciones deben poder satisfacer el contrato aunque difiera su arquitectura interna.

Tauri y Wails usan TypeScript para presentación; las operaciones de archivos quedan en Rust y Go respectivamente. React u otro framework web no está confirmado: elegir uno ligero y justificado al planificar. No acceder arbitrariamente al disco desde el frontend ni exponer comandos de shell genéricos.

Por simplicidad y seguridad, las seis versiones compartirán el mismo nombre de mutex de ejecución de Windows, con alcance de equipo y permisos mínimos adecuados. Solo se permite una operación activa de análisis/ejecución/recuperación del laboratorio a la vez, incluso si los perfiles son distintos; esto bloquea también raíces solapadas y evita coordinación compleja en la primera versión. Si no se puede abrir u obtener el mutex de forma segura, no ejecutar. Al abandonar un proceso el mutex se libera, pero la siguiente ejecución revisa la recuperación pendiente antes de escribir. La implementación que deja una operación incompleta registra un aviso de recuperación común en la raíz interna; otras versiones no adoptan su registro privado y bloquean hasta que la versión propietaria lo reconcilie. Revalidar archivos aun así, porque programas ajenos pueden modificarlos. Las pruebas comparativas ejecutan cada aplicación de manera secuencial.

## 9. Entregas y criterios de aceptación

### Hito 0 — validación de herramientas

Comprobar toolchains disponibles, compilación mínima y distribución Windows de cada toolkit antes de prometer instaladores. No instalar dependencias ni alterar configuraciones globales sin necesidad y autorización. Delphi requiere licencia y toolchain accesible; no asumir que está instalado. Validar especialmente Ruby/GTK. Si un entorno falta, distinguir código escrito, pruebas ejecutadas y compilación no verificada; no presentar un scaffold como aplicación terminada.

### Hito 1 — Rust unidireccional funcional

Selección de carpetas, unidades/espacio, análisis, vista previa, copia segura, versiones previas, progreso real, pausa/cancelación e informe final. Ejecutable de escritorio probado con carpetas temporales.

### Hito 2 — Rust con alcance completo

Perfiles e historial persistentes, sincronización bidireccional con base, conflictos y recuperación tras interrupciones. Esta versión fija la referencia de comportamiento para las demás.

### Hitos 3 a 7 — paridad en C#, Go, Python, Ruby y Delphi

Cada implementación alcanza el mismo contrato y supera los escenarios compartidos. No sustituir la copia real por simulaciones de progreso ni limitar las últimas versiones a una interfaz vacía.

Pruebas requeridas: archivos pequeños y grandes, cero bytes, directorios vacíos, Unicode y espacios, nombres/rutas largos con manejo explícito de límites, ocultos, permisos, archivos bloqueados o cambiantes, rutas iguales/anidadas, junctions, colisiones, cambios con igual tamaño/fecha, desconexión simulada, falta de espacio, pausa, cancelación y fallos inyectados antes/durante/después del reemplazo y antes de guardar la base.

Casos bidireccionales cubren primera ejecución, cambios de un lado, de ambos, cambios iguales, conflictos diferentes, eliminaciones de uno/ambos lados y renombrados. Verificar hashes finales, preservación de originales ante fallos, base consistente y ausencia de eliminaciones no solicitadas. NTFS/exFAT y escenarios físicos no disponibles quedan identificados como pendientes, no como aprobados.

Comparar rendimiento solo con builds de distribución y el mismo conjunto de datos, equipo, discos, política de hashes y condiciones de caché declaradas. Medir análisis, copia, verificación, memoria, CPU y respuesta de la UI por separado; no atribuir al lenguaje diferencias causadas por políticas distintas.

## 10. Qué queda a criterio de implementación

Elegir versiones estables compatibles al iniciar, bibliotecas mantenidas, tamaño de bloques, frecuencia de eventos, esquema físico SQLite, infraestructura de pruebas y empaquetador según herramientas disponibles. Documentar todas esas elecciones.

Toda desviación de las reglas de seguridad, alcance, política de conflictos o eliminación requiere revisar este diseño. No sustituir Delphi, Ruby u otra tecnología porque sea más difícil de compilar sin consultar al usuario.

## 11. Aprobación y pausa solicitada

El usuario aprobó este diseño el 2026-11-16 y pidió guardar el plan para revisarlo posteriormente por su cuenta. La aprobación cubre seis motores independientes, Rust primero y las políticas descritas. Elaborar y guardar el plan; no iniciar implementación, instalar herramientas ni crear código de producto hasta que el usuario solicite continuar.
