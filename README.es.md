# 🧠 BrainStick — tu IA privada en un pendrive

**Conecta, doble clic y a chatear.** BrainStick es un lanzador para Windows de un solo archivo y sin dependencias que convierte cualquier USB en un asistente de IA 100 % local, con [llama.cpp](https://github.com/ggml-org/llama.cpp) y el modelo Nemotron 3.5 Bolt de NVIDIA. No instala nada en el PC, no pide administrador, ni Python, ni nube.

[English](README.md)

## Por qué BrainStick

- **Portátil de verdad**: motor, modelo, configuración y logs viven junto al exe en la USB.
- **Cero instalación**: un binario estático de 7 MB.
- **GPU si la hay, CPU siempre**: con driver NVIDIA ≥ 551 usa CUDA 12.4 (runtime incluido, sin CUDA Toolkit); si no, prueba Vulkan (GPU AMD, Intel o integradas, con el driver que ya tengas) y, si esa GPU no arranca el servidor, vuelve a CPU en la misma sesión. Guarda los motores, así la misma USB sirve en cualquier PC sin redescargar.
- **Contexto inteligente**: 4096 / 8192 / 16384 tokens según VRAM/RAM en cada arranque.
- **Seguro por defecto**: solo `127.0.0.1`, CORS limitado a `localhost`, SHA-256 en cada descarga, extracción de zip segura e instalación atómica del motor.
- **Reanudable**: las descargas cortadas continúan donde se quedaron.

## Uso

1. Descarga `BrainStick.exe` de [Releases](https://github.com/golosw/brainstick/releases) y cópialo a una USB en **exFAT** (los modelos ocupan de 2,15 a 20,5 GB; el normal, 6,18 GB).
2. Doble clic y elige modelo; el menú sale en cada arranque (Intro = el recomendado según tu RAM, VRAM y espacio): `ligero` (Ministral 3 3B, 2,15 GB, para PCs y USB de 8 GB), `normal` (Nemotron 3.5 Bolt E4B, 6,18 GB) o `grande` (Qwen3.6 35B-A3B MoE, 20,5 GB, para GPU de 12 GB o más con 32 GB de RAM, o GPU de 16 GB). La primera vez descarga el motor y el modelo en `data\`. Los modelos se acumulan en la USB: si el recomendado para ese PC no está, Intro arranca el mejor que ya hay y descarga el recomendado en segundo plano mientras chateas (si cierras, se pausa y sigue en el próximo arranque). Con `elegir_modelo: "fijo"` en `data\config.json` no hay menú y se usa siempre `modelo`.
3. Se abre el chat en el navegador (`http://127.0.0.1:<puerto>`).
4. Pulsa **Enter** en la ventana negra para detenerlo y retirar la USB.

Si SmartScreen avisa: *Más información → Ejecutar de todos modos*.

Requisitos: Windows 10/11 x64, 2,9 / 7 / 22 GB libres según el modelo, 8 GB de RAM (16 recomendados), GPU opcional (NVIDIA o con driver Vulkan). Medido en Windows real: **~99 tokens/s** en un i3 con 32 GB de RAM y RTX 3060 12 GB (CUDA); ~10,5 tokens/s solo CPU con 4 hilos.

## Diagnóstico

```
BrainStick.exe diag
BrainStick.exe selftest
```

Mientras funciona, la consola muestra una línea por respuesta (tokens, tk/s, contexto usado), avisa si el contexto se queda corto y al cerrar resume la sesión. Los mensajes salen en el idioma de Windows (español o inglés); se fuerza con `"idioma": "es"|"en"` en `data\config.json` o con `BRAINSTICK_LANG`.

Al arrancar comprueba si hay versión nueva de BrainStick y pregunta antes de actualizar; el exe descargado se verifica con el `SHA256SUMS.txt` de la release y el anterior queda como `BrainStick.old.exe` hasta que la versión nueva arranca bien (para volver atrás, renómbralo). Se cambia con `"auto_update": "preguntar"|"auto"|"off"`. Sin internet sigue con la versión actual.

A partir del segundo arranque, al cerrar, BrainStick ofrece generar un informe anónimo de tu equipo y su velocidad (`data\informe-<fecha>.md`, sin nombre del equipo, usuario, rutas ni IP) para aportarlo a [`docs/equipos/`](docs/equipos/) por pull request o issue; no se envía nada solo. Responder `x` lo desactiva (`"recordar_colaboracion": false`).

Configuración, compilación y límites: ver el [README en inglés](README.md). Diseño original: [`docs/ESPECIFICACION.md`](docs/ESPECIFICACION.md).

Licencia [MIT](LICENSE).
