# Pendientes — BrainStick

Lista viva de mejoras futuras. Estado: `[ ]` propuesta · `[~]` aprobada / en curso · `[x]` hecha · `[-]` descartada (con motivo).
Al aprobar una, pasa a `ESTADO.md`; si cambia la arquitectura, anótala en `DECISIONES.md`.

## Propuestas (2026-11-29, para revisar)

### 1. [~] GPU AMD e Intel con Vulkan
- **Qué:** si no hay NVIDIA, probar Vulkan antes de caer a CPU. El release fijado `b12843` publica `llama-b12843-bin-win-vulkan-x64.zip` (comprobado con la API de GitHub).
- **Por qué:** hoy cualquier PC sin NVIDIA va por CPU (~10,5 t/s). Con Vulkan, las gráficas AMD/Intel e integradas pueden multiplicar la velocidad sin drivers extra.
- **Coste:** variante `vulkan` nueva en `data\engines\`, detección (probar `llama-server --list-devices`) y vuelta a CPU si falla. Prueba real en un PC con AMD/Intel.
- **Estado (2026-11-29):** hecho en local (`vulkan.go`; `modo_gpu` auto|vulkan|cpu; vuelta a CPU si el servidor no arranca con la GPU). Probado en Linux con el build Vulkan real: Intel HD 4400 detectada pero rechazada por llama.cpp → CPU en ~1 s; sin GPU visible → CPU. Falta: Windows con AMD/Intel donde Vulkan funcione.

### 2. [~] Release automática al etiquetar
- **Qué:** un workflow que, al hacer `git tag vX.Y.Z && git push --tags`, compile el exe, genere `SHA256SUMS.txt` y cree la release con los dos adjuntos.
- **Por qué:** quita el paso manual (y el fallo de subida de la v0.1.0); el exe publicado sale siempre del código etiquetado.
- **Coste:** un archivo `.github/workflows/release.yml`. Bajo.

### 3. [ ] Firmar el exe (adiós aviso de SmartScreen)
- **Qué:** firma de código para proyectos de código abierto (p. ej. SignPath Foundation, gratuito para OSS, o un certificado propio).
- **Por qué:** el aviso "Windows protegió su PC" es la mayor barrera para el usuario novato al que va dirigido.
- **Coste:** solicitud/cuenta externa (requiere tu aprobación), integrar la firma en el workflow de la mejora 2. Condiciones del servicio sin verificar aún.

### 4. [~] Catálogo de modelos según el equipo
- **Estado (2026-11-29, local, sin publicar):** `modelos.go` con ligero Ministral 3 3B (2,15 GB), normal Nemotron 3.5 Bolt E4B (6,18 GB) y grande Qwen3.6 35B-A3B MoE (20,54 GB), con hash fijado; menú y recomendación, migración a schema 4, selftest 43/43. Probado en Linux: menú, chat con el ligero y migraciones. Falta: Windows real y medir el grande desde BrainStick en la RTX 3060 (arranque con `--fit`, t/s).
- **Qué:** menú en el primer arranque (o `modelo` en `config.json`) con 2-3 GGUF elegidos por RAM/VRAM: uno ligero para equipos de 8 GB, el Nemotron actual por defecto, y uno mayor para GPU de 12 GB+.
- **Por qué:** hoy siempre baja 6,18 GB y pide 7 GB libres; un modelo pequeño permitiría USB de 8 GB y PCs modestos. `model_url` ya admite cualquier GGUF, falta la selección y los hashes fijados.
- **Coste:** elegir y medir los modelos (licencias incluidas), tabla en el código, `selftest` de la selección.

### 5. [~] Consola en el idioma del sistema
- **Qué:** mensajes de la ventana negra en español o inglés según el idioma de Windows (`GetUserDefaultUILanguage`), con español por defecto.
- **Por qué:** el README principal está en inglés pero todos los mensajes del exe están en español; un usuario extranjero no entiende qué hacer en el primer arranque.
- **Coste:** tabla de cadenas en `main.go` (sin dependencias externas), prueba con ambos idiomas.
- **Estado (2026-11-29):** hecho en local (`idioma.go`, `tr()` en `main.go`, clave `idioma` y `BRAINSTICK_LANG`); probado en Linux con `es` y `en`. Falta probar la detección real en un Windows en inglés. `diag`/`selftest` siguen en español a propósito.

## Añadidas por el autor (2026-11-29)

### 6. [~] Autoactualización al arrancar
- **Qué:** al iniciar, consultar la última release de `golosw/brainstick` (API de GitHub, `releases/latest`). Si hay versión nueva: descargar `BrainStick.exe`, verificarlo contra su `SHA256SUMS.txt`, sustituir el exe y relanzarse.
- **Cómo:** el exe necesita saber su propia versión (`-ldflags "-X main.version=vX.Y.Z"` en la compilación). Windows no deja sobrescribir un exe en marcha: renombrar el actual a `BrainStick.old.exe`, colocar el nuevo, relanzar y borrar el `.old` en el siguiente arranque. Sin internet o si falla, avisa y sigue con la versión actual, sin bloquear el chat.
- **Opciones:** `auto_update` en `config.json` (`preguntar` por defecto / `auto` / `off`).
- **Depende de:** la mejora 2 (release automática con `SHA256SUMS.txt`). Riesgo: una release mala llega a todas las USB, por eso la verificación del hash es obligatoria y conviene poder volver al `.old`.
- **Estado (2026-11-29):** hecho en local (`actualizar.go`). Probado en Linux con release falsa local y llama-server real: actualiza v0.1.0→v0.2.0 y se relanza; el `.old` se borra en el siguiente arranque normal; hash malo, sin red y "n" siguen con la versión actual. La API real de GitHub detecta v0.1.0. Falta: en Windows real (renombrar el exe en marcha, también en exFAT/FAT32) y la primera actualización real desde una release publicada.

### 7. [~] Log ampliado: límite de contexto y rendimiento (tk/s)
- **Qué:** analizar la salida de `llama-server`, que ya se guarda en `data\logs\server.log` (`main.go:1250`), y resumirla en `lanzador.log` y en la consola:
  - **Límite de contexto:** detectar el error `request (N tokens) exceeds the available context size (M)` (ya visto en una prueba real) y registrar los tokens pedidos frente al contexto disponible, el contexto elegido y su motivo (VRAM/RAM), más una sugerencia clara (nuevo chat o `contexto` mayor).
  - **Rendimiento:** por cada respuesta, los tokens/s de lectura del prompt y de generación, los tokens generados y el uso de contexto. Al cerrar, un resumen de la sesión: media de tk/s, número de peticiones, motor (CPU/CUDA) y hardware (CPU, RAM, GPU/VRAM).
- **Por qué:** saber por qué falla un chat largo sin abrir `server.log` a mano, y tener cifras comparables entre equipos (p. ej. ~99 tk/s en RTX 3060 frente a ~10,5 en CPU).
- **Cómo:** leer las líneas de tiempos de `llama-server` (o consultar su endpoint `/metrics` con `--metrics`), probado contra una salida real; rotar `server.log` para que no crezca sin límite en la USB.
- **Estado (2026-11-29):** hecho en local (`rendimiento.go`): análisis en vivo de stdout/stderr, avisos, resumen al cerrar, `server.log` con tope de 20 MiB y `server.prev.log`. Probado contra llama-server b12843 real en Linux. Falta verlo en Windows con CUDA y el modelo grande. `Estadisticas` queda lista para el informe de la mejora 8.

### 8. [~] Recordatorio de colaboración: informe de equipo + ayuda para el PR
- **Qué:** a partir del **segundo arranque** (contador en `state.json`), al cerrar la sesión la consola ofrece: *"¿Quieres ayudar a mejorar BrainStick compartiendo el rendimiento de tu equipo? [S/n/no volver a preguntar]"*.
- **Si acepta:** genera `data\informe-<fecha>.md` con:
  - **Equipo:** Windows (versión), CPU (modelo y núcleos), RAM, GPU, VRAM y driver, sistema de archivos de la USB.
  - **BrainStick:** versión del exe, `llama_tag`, motor (CPU/CUDA/Vulkan), contexto elegido y motivo, modelo y su SHA256.
  - **Estadísticas** (de la mejora 7): tk/s medios de generación y de prompt, peticiones, errores de límite de contexto, tiempo de arranque.
  - **Ayuda para el PR**, paso a paso y en el propio md: abrir el enlace `https://github.com/golosw/brainstick/new/main/docs/equipos?filename=<cpu>-<gpu>.md` (GitHub ofrece crear el fork; comportamiento del enlace por comprobar al implementar), pegar el contenido y pulsar *Propose changes → Create pull request*. Alternativa sin PR: issue con plantilla `hardware_report.md`.
  - La consola abre la carpeta del informe y el enlace en el navegador.
- **Privacidad (obligatorio, en código, no por confianza):** sin nombre de equipo, usuario, rutas, IP ni números de serie; el md se muestra antes de compartirlo y no se envía nada automáticamente.
- **En el repo:** carpeta `docs/equipos/` + tabla resumen en el README ("Rendimiento en equipos reales"), plantilla de issue y una comprobación en la CI que valide el formato de los informes recibidos.
- **Depende de:** la mejora 7 (estadísticas de tk/s). "No volver a preguntar" se guarda en `config.json` (`recordar_colaboracion: false`).
- **Estado (2026-11-29):** hecho en local (`informe.go`, subcomando `validar-informes`, `docs/equipos/`, plantilla de issue, paso de CI). Probado en Linux con llama-server real (arranque 1 no pregunta; arranque 2 genera y valida el informe; `x` guarda `false`). Falta: probar en Windows (versión, sistema de archivos, apertura de carpeta/enlace) y comprobar en GitHub si el enlace `/new/` con `value=` rellena el contenido.

### 9. [x] Instalar Visual C++ automáticamente si falta
- Publicada en v0.2.2; falta solo probarla en un Windows limpio.

### 10. [x] Menú de modelo en cada arranque y modelos acumulados en la USB (2026-11-30)
- Problema real: tras usar la USB en el portátil (Vulkan, se quedó `ligero`), en la torre con RTX arrancaba `ligero` sin dar opción.
- Hecho en local: menú en cada arranque (`elegir_modelo: inicio`, schema 5) con el estado de cada modelo en la USB; si el recomendado para el equipo no está, Intro arranca el mejor que ya hay y baja el recomendado en segundo plano (pausa/reanuda con `.part`); huella de integridad por modelo para cambiar sin re-hash.
- Publicada en v0.2.3. Probada por Gonzalo (2026-11-30): torre RTX según lo esperado y, con la misma USB, el portátil descargó Vulkan y funcionó.

## Otras ideas sueltas
- Probar en un PC sin NVIDIA el exe v0.1.0 (pendiente de verificación, no mejora).
- [x] No recalcular el SHA-256 del modelo en cada arranque (2026-11-30): huella tamaño+fecha en `state.json` tras verificar; si cambia, se vuelve a calcular entero.

### 11. [~] Cierre ordenado al cerrar la ventana con la X (2026-11-30)
- Problema real (log de Gonzalo): ninguna sesión registraba el resumen → se cierra con la X; sin resumen, sin oferta de informe y sin huella del modelo bajado en segundo plano. Además el aviso de exFAT salía siempre en Windows.
- Hecho en local: `signal.Notify` (Ctrl+C y CTRL_CLOSE_EVENT→SIGTERM) → mismo cierre que Enter, sin preguntas, resumen primero; aviso de exFAT solo si la USB es FAT/FAT32.
- Falta: probar la X en Windows real (Windows da ~5 s).

### 12. [ ] Linux: motor CUDA/Vulkan y detección NVIDIA (2026-12-08)
- Hoy `detectarNVIDIA` solo corre en Windows (`main.go`, `runtime.GOOS != "windows"`) y el instalador de motor busca assets `win` (`AssetKeywords`, `DECISIONES.md`). La release incluye también `BrainStick-linux-x64`, pero en Linux no hay GPU automática.
- Qué falta: elegir assets `linux-*` de llama.cpp (CPU, Vulkan, CUDA), revisar el umbral de driver (el 551 es de Windows; en Linux es otro), y comprobar qué hace hoy el instalador de motor con los assets `win` en Linux y el auto-update (nombre de asset `BrainStick-linux-x64`).
- **Hecho 2026-12-08 (local, sin publicar):** Linux con CPU y Vulkan en el instalador (`ubuntu-x64` / `ubuntu-vulkan-x64`, `.tar.gz`, `llama-server` sin `.exe`, `candidatosMotor` ya no limita Vulkan a Windows, actualizador busca `BrainStick-linux-x64`). **Hecho 2026-12-08 (local, sin publicar):** CUDA 12.8 y detección NVIDIA en Linux; probado en la torre (RTX 3060) con el grande: 45,9 tk/s, contexto 131072. Ver `ESTADO.md`. Pendiente: otra distro/driver, Vulkan en NVIDIA.
- Pruebas: Vulkan se puede probar en esta máquina (Intel HD Graphics 4400 por Mesa, según `lspci` y `vulkaninfo`; `nvidia-smi` está instalado pero `lspci` no muestra ninguna GPU NVIDIA). CUDA en Linux no se puede probar aquí: falta una máquina Linux con NVIDIA; sin ella no se da por hecho.
