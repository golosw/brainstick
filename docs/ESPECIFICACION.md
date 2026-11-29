# IA local portable en USB (llama.cpp + Nemotron 3.5 Bolt)

## 1. Objetivo
Un único `Iniciar.exe` que el usuario novato copia o ejecuta desde una USB, **sin instalar nada en el PC** (ni Python, ni runtimes, ni permisos de administrador) y que:

1. En el **primer arranque**: descarga llama.cpp y el modelo, todo dentro de la carpeta del exe.
2. En los **siguientes arranques**: detecta que ya está instalado y **abre el chat directamente**.
3. Usa la interfaz web que ya trae `llama-server`, sin crear una web propia.
4. Al cerrar, detiene el servidor para poder expulsar la USB.

## 2. Contexto: qué es el modelo
- **NVIDIA Nemotron 3.5 Bolt E4B 4GB**, publicado el 23-oct-2026. Modelo de lenguaje pequeño y abierto, de unos 4 GB, pensado para ejecutarse en local.
- Es un ajuste de Gemma-4-E4B-it, orientado a conversación, uso de herramientas y seguimiento de instrucciones.
- Hay una versión GGUF Q4_K_M lista para llama.cpp.
- Licencia mostrada en el vídeo: OpenMDW 1.1. Conviene revisarla si se va a usar comercialmente.
- Ojo: existe también **Bolt 74B-A9B de 24 GB**, que no es el que cabe en una USB pequeña.

## 3. Principio de portabilidad (lo más importante)
- **Cero dependencias en el PC:** el exe se empaqueta con todo lo necesario (PyInstaller incluye el intérprete de Python). El usuario no necesita Python.
- **Todo dentro de la carpeta del exe:** el lanzador calcula su ruta con `sys.executable` y usa siempre rutas **relativas**. Nunca usa `C:\Users\...`, `%APPDATA%` ni `%TEMP%` para guardar datos. (Ver nota sobre `--onefile` abajo.)
- **Sin letras de unidad fijas:** la USB puede ser `E:`, `F:`... según el equipo.
- **Sin administrador:** solo se copian y descomprimen archivos.
- **Servidor solo local:** `--host 127.0.0.1`, para no exponerlo a la red.

### Nota sobre `--onefile`
PyInstaller `--onefile` se autodescomprime en una carpeta temporal del PC al ejecutarse. Eso no afecta a los datos del usuario (que van en la USB), pero deja archivos temporales y es lo que más falsos positivos da en antivirus. Alternativa: `--onedir` (carpeta con el exe y sus librerías), que es 100 % autocontenida.

## 4. Estructura en la USB
```
USB:\
├─ Iniciar.exe            <- lanzador (lo único que toca el usuario)
├─ LEEME.txt              <- instrucciones de 5 líneas en español
└─ data\
   ├─ engine\             <- llama.cpp (llama-server.exe + DLLs)
   ├─ models\             <- modelo .gguf
   ├─ config.json         <- modelo, puerto, contexto, versión fijada
   ├─ state.json          <- qué está instalado y verificado
   ├─ downloads\          <- archivos .part (para reanudar)
   └─ logs\               <- server.log y log del lanzador
```
Recomendación: formatear la USB en **exFAT**. FAT32 limita los archivos a 4 GB y el modelo está al límite.

## 5. Flujo del lanzador
```
Inicio
 ├─ ¿Existe data\state.json con engine_ok y model_ok, y los archivos existen?
 │    ├─ SÍ  -> saltar instalación -> arrancar servidor -> abrir chat   (segundos)
 │    └─ NO  -> primer arranque:
 │         1. Comprobar entorno (USB escribible, espacio libre, internet)
 │         2. Descargar llama.cpp (zip oficial de GitHub) -> data\engine
 │         3. Descargar modelo GGUF (reanudable) -> data\models
 │         4. Verificar SHA256 y marcar state.json
 │         5. Arrancar servidor -> abrir chat
 └─ Al cerrar: detener llama-server (para expulsar la USB)
```

### Pasos detallados
1. **Entorno:** escritura en la USB, espacio libre (>= 4,5 GB), conexión, sistema de ficheros.
2. **Motor:** consultar la API de releases de llama.cpp, elegir el zip de Windows x64 (CPU, el más seguro) y descomprimirlo en `data\engine`. Fijar una versión probada en `config.json` en vez de bajar siempre la última.
3. **Modelo:** descargar a `.part`, reanudar si se corta, comprobar hash y renombrar solo al terminar bien.
4. **Arranque:** `llama-server -m data\models\modelo.gguf --host 127.0.0.1 --port <libre> -c 4096`.
5. **Espera:** consultar `/health` hasta que responda y mostrar "Cargando modelo...".
6. **Chat:** abrir `http://127.0.0.1:<puerto>` en el navegador. La UI viene integrada en `llama-server`.
7. **Cierre:** terminar el proceso del servidor y cerrar logs.

## 6. Diseño para novatos
- Un solo doble clic; sin menús ni términos técnicos.
- Mensajes claros: "Descargando el cerebro de la IA (3,8 GB)...", con porcentaje y tiempo restante.
- Segundo arranque inmediato: directo al chat.
- Autorreparación: si falta un archivo o el hash falla, se vuelve a descargar sin preguntar.
- Puerto libre automático.
- Funciona sin internet cuando ya está todo instalado.
- Botón o mensaje "Detener y salir" y "Copiar diagnóstico" para pedir ayuda.
- Aviso en `LEEME.txt` sobre SmartScreen y antivirus.

## 7. Decisiones técnicas
| Tema | Recomendación |
|---|---|
| Lenguaje | Python empaquetado con PyInstaller (Go o Rust darían un exe más ligero) |
| Empaquetado | `--onedir` para evitar temporales y falsos positivos; `--onefile` si se prioriza un solo archivo |
| Motor | Zip oficial de llama.cpp para Windows x64 (CPU); variante CUDA opcional |
| Modelo | GGUF Q4_K_M, descarga reanudable con verificación SHA256 |
| Antivirus | Firmar el exe y descargar solo de orígenes oficiales |
| Sistema | Solo Windows al inicio |
| Versiones | Fijar versión de llama.cpp en `config.json` |

## 8. Código base (Python, solo librería estándar)
```python
# iniciar.py  ->  pyinstaller --onedir --name Iniciar iniciar.py
import hashlib, json, shutil, socket, subprocess, sys
import time, urllib.request, webbrowser, zipfile
from pathlib import Path

MODEL_URL = "https://huggingface.co/nvidia/NVIDIA-Nemotron-3.5-Bolt-E4B-4GB/resolve/main/Nemotron-3.5-Bolt-E4B-Q4_K_M.gguf"
MODEL_FILE = "modelo.gguf"
MODEL_SHA256 = ""          # rellenar con el hash real
MODEL_MIN_GB = 4.5
LLAMA_API = "https://api.github.com/repos/ggml-org/llama.cpp/releases/latest"
ASSET_KEYWORDS = ["win", "cpu", "x64"]
CTX_SIZE = 4096

BASE = Path(sys.executable if getattr(sys, "frozen", False) else __file__).resolve().parent
DATA = BASE / "data"
ENGINE, MODELS, DL, LOGS = (DATA / d for d in ("engine", "models", "downloads", "logs"))
STATE = DATA / "state.json"

def say(m): print(f"\n>> {m}", flush=True)

def fail(m):
    print(f"\n[ERROR] {m}")
    input("\nPulsa Enter para salir...")
    sys.exit(1)

def load_state():
    return json.loads(STATE.read_text()) if STATE.exists() else {}

def save_state(s):
    STATE.write_text(json.dumps(s, indent=2))

def check_env():
    for d in (ENGINE, MODELS, DL, LOGS):
        try:
            d.mkdir(parents=True, exist_ok=True)
        except OSError:
            fail("No puedo escribir en la USB (¿protegida contra escritura?).")
    if shutil.disk_usage(BASE).free / 1e9 < MODEL_MIN_GB and not (MODELS / MODEL_FILE).exists():
        fail(f"Poco espacio libre en la USB. Se necesitan {MODEL_MIN_GB} GB.")

def download(url, dest, label):
    part = DL / (dest.name + ".part")
    start = part.stat().st_size if part.exists() else 0
    req = urllib.request.Request(url, headers={"User-Agent": "usb-llama-launcher"})
    if start:
        req.add_header("Range", f"bytes={start}-")
    try:
        with urllib.request.urlopen(req, timeout=30) as r:
            if start and r.status != 206:
                start = 0
            total = int(r.headers.get("Content-Length", 0)) + start
            done, t0 = start, time.time()
            with open(part, "ab" if start else "wb") as f:
                while chunk := r.read(1 << 20):
                    f.write(chunk)
                    done += len(chunk)
                    if total:
                        sp = (done - start) / max(time.time() - t0, 1e-6)
                        eta = (total - done) / max(sp, 1)
                        print(f"\r{label}: {done/total*100:5.1f}%  quedan ~{eta/60:.0f} min   ", end="", flush=True)
        print()
    except Exception as e:
        fail(f"Fallo de descarga ({e}). Vuelve a ejecutar para reanudar.")
    shutil.move(str(part), str(dest))

def sha256(p):
    h = hashlib.sha256()
    with open(p, "rb") as f:
        while b := f.read(1 << 20):
            h.update(b)
    return h.hexdigest()

def find_server():
    return next(ENGINE.rglob("llama-server.exe"), None)

def install_engine(state):
    exe = find_server()
    if exe and state.get("engine_ok"):
        return exe                      # ya instalado: no hace nada
    say("Instalando el motor de IA (llama.cpp)...")
    try:
        req = urllib.request.Request(LLAMA_API, headers={"User-Agent": "usb-llama-launcher"})
        rel = json.load(urllib.request.urlopen(req, timeout=30))
    except Exception as e:
        fail(f"No pude consultar GitHub ({e}). ¿Hay internet?")
    assets = [a for a in rel["assets"] if a["name"].endswith(".zip")
              and all(k in a["name"].lower() for k in ASSET_KEYWORDS)
              and "cuda" not in a["name"].lower()]
    if not assets:
        fail("No encontré el paquete de llama.cpp para Windows.")
    z = DL / assets[0]["name"]
    download(assets[0]["browser_download_url"], z, "Motor")
    shutil.rmtree(ENGINE, ignore_errors=True)
    ENGINE.mkdir(parents=True)
    with zipfile.ZipFile(z) as zf:
        zf.extractall(ENGINE)
    z.unlink(missing_ok=True)
    exe = find_server()
    if not exe:
        fail("El paquete no contiene llama-server.exe.")
    state.update(engine_ok=True, engine_version=rel.get("tag_name"))
    save_state(state)
    return exe

def install_model(state):
    model = MODELS / MODEL_FILE
    if model.exists() and state.get("model_ok"):
        return model                    # ya instalado: no hace nada
    say("Descargando el modelo de IA (puede tardar un rato)...")
    download(MODEL_URL, model, "Modelo")
    if MODEL_SHA256 and sha256(model) != MODEL_SHA256.lower():
        model.unlink(missing_ok=True)
        fail("El modelo descargado está corrupto. Vuelve a ejecutar.")
    state["model_ok"] = True
    save_state(state)
    return model

def free_port(start=8080):
    for p in range(start, start + 50):
        with socket.socket() as s:
            if s.connect_ex(("127.0.0.1", p)) != 0:
                return p
    fail("No encuentro un puerto libre.")

def wait_ready(port, proc, timeout=180):
    t0 = time.time()
    while time.time() - t0 < timeout:
        if proc.poll() is not None:
            fail("El servidor se cerró al arrancar. Mira data\\logs\\server.log")
        try:
            with urllib.request.urlopen(f"http://127.0.0.1:{port}/health", timeout=2) as r:
                if r.status == 200:
                    return
        except Exception:
            pass
        print("\rCargando el modelo en memoria...", end="", flush=True)
        time.sleep(1)
    fail("El modelo tardó demasiado en cargar.")

def main():
    print("=== IA local portátil ===")
    check_env()
    state = load_state()
    engine = install_engine(state)
    model = install_model(state)
    port = free_port()
    say("Arrancando...")
    log = open(LOGS / "server.log", "w")
    proc = subprocess.Popen(
        [str(engine), "-m", str(model), "--host", "127.0.0.1",
         "--port", str(port), "-c", str(CTX_SIZE)],
        stdout=log, stderr=subprocess.STDOUT, cwd=str(engine.parent),
        creationflags=getattr(subprocess, "CREATE_NO_WINDOW", 0))
    try:
        wait_ready(port, proc)
        url = f"http://127.0.0.1:{port}"
        say(f"¡Listo! Abriendo {url}")
        webbrowser.open(url)
        input("\nDeja esta ventana abierta mientras usas la IA.\n"
              "Pulsa Enter para cerrar y poder quitar la USB.\n")
    finally:
        proc.terminate()
        try:
            proc.wait(timeout=10)
        except subprocess.TimeoutExpired:
            proc.kill()
        log.close()

if __name__ == "__main__":
    main()
```

## 9. Cómo generar el exe (lo hace el desarrollador, no el novato)
```
pip install pyinstaller
pyinstaller --onedir --name Iniciar iniciar.py
```
Copiar el resultado a la USB. El usuario final **no necesita Python**; solo hace doble clic en `Iniciar.exe`.

## 10. Mejoras futuras
- Detección de GPU NVIDIA y descarga de la variante CUDA.
- Ventana con tkinter (barra de progreso y botón "Detener").
- Verificar el hash del zip de llama.cpp.
- Ajustar contexto o modelo según la RAM disponible.
- Versiones para macOS y Linux (un lanzador y unos binarios por sistema).
- Firma de código del exe.

## 11. Enlaces
- Modelo (Hugging Face, NVIDIA): https://huggingface.co/nvidia/NVIDIA-Nemotron-3.5-Bolt-E4B-4GB
- Fichero GGUF Q4_K_M: https://huggingface.co/nvidia/NVIDIA-Nemotron-3.5-Bolt-E4B-4GB/blob/1db54d5b12533ff1bcaa8e42cf4c667988a1f1be/Nemotron-3.5-Bolt-E4B-Q4_K_M.gguf
- GGUF de Unsloth: https://huggingface.co/unsloth/NVIDIA-Nemotron-3.5-Bolt-E4B-GGUF
- Página oficial del modelo: https://research.nvidia.com/labs/nemotron/Nemotron-3.5-Bolt-E4B-4GB/
- Anuncio de NVIDIA: https://blogs.nvidia.com/blog/nemotron-3-5-super-vl/
- Bolt 74B-A9B (24 GB): https://research.nvidia.com/labs/nemotron/Nemotron-3.5-Bolt-24GB/
- Releases de llama.cpp: https://github.com/ggml-org/llama.cpp/releases
- Web UI de llama.cpp: https://llama.app/docs/webui
- Servidor de llama.cpp (opciones): https://android.googlesource.com/platform/external/ggml-org/llama.cpp/+/refs/tags/studio-2026.1.1/tools/server
- Llama for Windows (alternativa no portable): https://huggingface.co/blog/huggingface/llama-windows
