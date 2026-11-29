package main

// Catálogo de modelos (mejora 4): tres GGUF con hash fijado, elegidos por tamaño
// para que BrainStick quepa en USB de 8 GB y PCs modestos (ligero), mantenga el
// modelo de siempre (normal) o aproveche una GPU de 12 GB o más (grande).
// La clave "modelo" de config.json elige uno; "personalizado" respeta model_url,
// model_file, model_sha256 y model_min_gb tal cual. Vacía = menú en el primer arranque.

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

type modeloCatalogo struct {
	ID       string
	Nombre   string
	URL      string
	Archivo  string // nombre en data/models
	SHA256   string
	TamGB    float64 // tamaño del GGUF (GB decimales, como el espacio libre)
	MinGB    float64 // espacio libre exigido antes de descargar
	Licencia string
}

const modeloPersonalizado = "personalizado"

// Tamaños y hashes de la API de Hugging Face (tree/main, lfs.oid) el 2026-11-29.
var catalogoModelos = []modeloCatalogo{
	{
		// Denso: en CPU va ~8x más rápido procesando el prompt que Nemotron 3 Nano 4B (híbrido).
		ID: "ligero", Nombre: "Mistral Ministral 3 3B Instruct (Q4_K_M)",
		URL:     "https://huggingface.co/mistralai/Ministral-3-3B-Instruct-2512-GGUF/resolve/main/Ministral-3-3B-Instruct-2512-Q4_K_M.gguf",
		Archivo: "modelo-ligero.gguf", SHA256: "9ed150d4367e68df0ac8e1540f6ddc65b42d0ee26378329d1ecbca60f93fc5f8",
		TamGB: 2.15, MinGB: 2.9, Licencia: "Apache-2.0",
	},
	{
		// Archivo "modelo.gguf": el mismo de las versiones anteriores, sin volver a descargar.
		ID: "normal", Nombre: "NVIDIA Nemotron 3.5 Bolt E4B (Q4_K_M)",
		URL:     "https://huggingface.co/nvidia/NVIDIA-Nemotron-3.5-Bolt-E4B-4GB/resolve/main/Nemotron-3.5-Bolt-E4B-Q4_K_M.gguf",
		Archivo: "modelo.gguf", SHA256: hashModeloConfirmado,
		TamGB: 6.18, MinGB: 7.0, Licencia: "OpenMDW 1.1",
	},
	{
		// MoE de 3B activos: lo que no cabe en la GPU (expertos) lo deja llama.cpp en RAM
		// con --fit (activo por defecto) y sigue yendo rápido. Pide VRAM + RAM >= 30 GB.
		ID: "grande", Nombre: "Qwen3.6 35B-A3B MoE (Q4_K_M)",
		URL:     "https://huggingface.co/ggml-org/Qwen3.6-35B-A3B-GGUF/resolve/main/Qwen3.6-35B-A3B-Q4_K_M.gguf",
		Archivo: "modelo-grande.gguf", SHA256: "f4ffe03c9139e6a905a5d346f77d9fabdd179367c3280dfd005d1e75ca5ed8c8",
		TamGB: 20.54, MinGB: 22.0, Licencia: "Apache-2.0",
	},
}

func buscarModelo(id string) (modeloCatalogo, bool) {
	id = strings.ToLower(strings.TrimSpace(id))
	for _, m := range catalogoModelos {
		if m.ID == id {
			return m, true
		}
	}
	return modeloCatalogo{}, false
}

// recomendarModelo: el mayor que el equipo mueve con soltura y cabe en el disco.
// vramGB es la de la GPU NVIDIA detectada (0 si no hay); ramGB la RAM total.
func recomendarModelo(ramGB, vramGB, discoGB float64) (string, string) {
	normal, _ := buscarModelo("normal")
	grande, _ := buscarModelo("grande")
	switch {
	case discoGB > 0 && discoGB < normal.MinGB:
		return "ligero", fmt.Sprintf(tr("solo hay %.1f GB libres", "only %.1f GB free"), discoGB)
	case vramGB >= 11.5 && ramGB+vramGB >= 30 && (discoGB <= 0 || discoGB >= grande.MinGB):
		return "grande", fmt.Sprintf(tr("GPU con %.0f GB de VRAM", "GPU with %.0f GB of VRAM"), vramGB)
	case vramGB >= 6:
		return "normal", fmt.Sprintf(tr("GPU con %.0f GB de VRAM", "GPU with %.0f GB of VRAM"), vramGB)
	case ramGB > 0 && ramGB < 12:
		return "ligero", fmt.Sprintf(tr("%.0f GB de RAM", "%.0f GB of RAM"), ramGB)
	}
	return "normal", tr("equipo sin limitaciones claras", "no clear limits on this machine")
}

// aplicarModelo copia los datos del catálogo a la config. Devuelve si cambió algo.
func aplicarModelo(cfg *Config) (bool, error) {
	id := strings.ToLower(strings.TrimSpace(cfg.Modelo))
	if id == modeloPersonalizado {
		return false, nil
	}
	m, ok := buscarModelo(id)
	if !ok {
		return false, fmt.Errorf(tr("modelo desconocido en config.json: %q (usa ligero, normal, grande o personalizado)",
			"unknown modelo in config.json: %q (use ligero, normal, grande or personalizado)"), cfg.Modelo)
	}
	antes := *cfg
	cfg.Modelo, cfg.ModelURL, cfg.ModelFile, cfg.ModelSHA256, cfg.ModelMinGB = m.ID, m.URL, m.Archivo, m.SHA256, m.MinGB
	return antes.Modelo != cfg.Modelo || antes.ModelURL != cfg.ModelURL || antes.ModelFile != cfg.ModelFile ||
		antes.ModelSHA256 != cfg.ModelSHA256 || antes.ModelMinGB != cfg.ModelMinGB, nil
}

// interpretarEleccion: "" = recomendado; número (1..n) o id del catálogo.
func interpretarEleccion(resp, recomendado string) (string, bool) {
	r := strings.ToLower(strings.TrimSpace(resp))
	if r == "" {
		return recomendado, true
	}
	if n, err := strconv.Atoi(r); err == nil && n >= 1 && n <= len(catalogoModelos) {
		return catalogoModelos[n-1].ID, true
	}
	if m, ok := buscarModelo(r); ok {
		return m.ID, true
	}
	return "", false
}

// elegirModelo muestra el menú del primer arranque. Sin consola (EOF) usa el recomendado.
func elegirModelo(entrada *bufio.Reader, recomendado, motivo string) string {
	fmt.Println(tr("\nElige el modelo de IA (se descarga una sola vez):", "\nChoose the AI model (downloaded only once):"))
	for i, m := range catalogoModelos {
		marca := ""
		if m.ID == recomendado {
			marca = tr("  <- recomendado", "  <- recommended")
		}
		fmt.Printf("  %d) %-7s %-42s %5.2f GB  %s%s\n", i+1, m.ID, m.Nombre, m.TamGB, m.Licencia, marca)
	}
	for intento := 0; intento < 3; intento++ {
		fmt.Printf(tr("Número o nombre [Intro = %s, por %s]: ", "Number or name [Enter = %s, because of %s]: "), recomendado, motivo)
		resp, err := entrada.ReadString('\n')
		if err != nil && resp == "" {
			fmt.Println()
			return recomendado
		}
		if id, ok := interpretarEleccion(resp, recomendado); ok {
			return id
		}
		fmt.Println(tr("Opción no válida.", "Invalid option."))
	}
	return recomendado
}

// resolverModelo: deja la config con un modelo concreto (preguntando si hace falta)
// y la guarda si ha cambiado.
func resolverModelo(cfg *Config, entrada *bufio.Reader) error {
	if strings.TrimSpace(cfg.Modelo) == "" {
		libre := 0.0
		if b, err := espacioLibre(baseDir); err == nil {
			libre = float64(b) / 1e9
		}
		nv := detectarNVIDIA()
		ram := memoriaTotalGB()
		rec, motivo := recomendarModelo(ram, nv.VRAMGB, libre)
		logLinea("INFO", fmt.Sprintf("Modelo recomendado=%s (RAM %.1f GB, VRAM NVIDIA %.1f GB, disco libre %.1f GB)", rec, ram, nv.VRAMGB, libre))
		cfg.Modelo = elegirModelo(entrada, rec, motivo)
		if cfg.Modelo == "grande" && nv.VRAMGB < 11.5 {
			logLinea("AVISO", tr("El modelo grande sin una GPU de 12 GB (y 32 GB de RAM) irá muy lento (se puede cambiar en data\\config.json, clave modelo)",
				"The large model without a 12 GB GPU (and 32 GB of RAM) will be very slow (change it in data\\config.json, key modelo)"))
		}
	}
	cambio, err := aplicarModelo(cfg)
	if err != nil {
		return err
	}
	if cambio {
		if err := escribirJSON(configPath, cfg); err != nil {
			return err
		}
	}
	logLinea("INFO", fmt.Sprintf(tr("Modelo: %s (%s)", "Model: %s (%s)"), cfg.Modelo, cfg.ModelFile))
	otrosModelosEnDisco(cfg.ModelFile)
	return nil
}

// otrosModelosEnDisco avisa de GGUF del catálogo que ya no se usan (ocupan la USB).
func otrosModelosEnDisco(enUso string) {
	for _, m := range catalogoModelos {
		if m.Archivo == enUso {
			continue
		}
		if fi, err := os.Stat(filepath.Join(modelsDir, m.Archivo)); err == nil {
			logLinea("INFO", fmt.Sprintf(tr("Modelo sin usar en disco: %s (%.1f GB); puedes borrarlo si necesitas espacio",
				"Unused model on disk: %s (%.1f GB); you can delete it if you need space"), filepath.Join(modelsDir, m.Archivo), float64(fi.Size())/1e9))
		}
	}
}

// modeloTrasMigrar: valor de "modelo" para configs anteriores al schema 4.
// La URL de siempre con el modelo ya bajado = "normal" (sin preguntar ni descargar);
// sin bajar = menú; cualquier otra URL = "personalizado".
func modeloTrasMigrar(cfg Config, existeArchivo bool) string {
	normal, _ := buscarModelo("normal")
	if strings.TrimSpace(cfg.ModelURL) != normal.URL {
		return modeloPersonalizado
	}
	if existeArchivo {
		return "normal"
	}
	return ""
}
