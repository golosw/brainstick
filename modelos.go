package main

// Catálogo de modelos (mejora 4): tres GGUF con hash fijado, elegidos por tamaño
// para que BrainStick quepa en USB de 8 GB y PCs modestos (ligero), mantenga el
// modelo de siempre (normal) o aproveche una GPU de 12 GB o más (grande).
// La clave "modelo" de config.json guarda el último usado (elegir_modelo=inicio
// vuelve a preguntar en cada arranque según el equipo); "personalizado" respeta model_url,
// model_file, model_sha256 y model_min_gb tal cual. Vacía = menú en el primer arranque.

import (
	"bufio"
	"context"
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
	// Contexto automático por nivel de recursos (alto, medio, bajo); vacío = 16384/8192/4096.
	// Sirve para modelos cuya caché KV por token es pequeña (atención híbrida).
	Contextos [3]int
	// Si KVBytesToken > 0, el contexto automático se calcula con el presupuesto de memoria
	// (VRAM + RAM libre − modelo − reserva) en vez de usar Contextos. CtxNativo es el tope del modelo.
	KVBytesToken int
	CtxNativo    int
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
		// Híbrido (qwen35moe): solo 10 de 40 capas con atención completa, 2 cabezas KV de 256
		// → ~20 KB/token en f16 (65536 tokens ≈ 1,3 GB). Además piensa en voz alta: respuestas
		// de 2-3k tokens llenaban 16384 en 3-4 turnos (log real de la torre, 2026-11-30).
		Contextos:    [3]int{65536, 32768, 16384},
		KVBytesToken: 20480, CtxNativo: 262144,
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
	id, _ := menuModelos(entrada, planModelo{PorDefecto: recomendado}, recomendado, motivo, nil)
	return id
}

// planModelo: qué hace Intro en el menú. Fondo = modelo que se baja mientras se chatea.
type planModelo struct {
	PorDefecto string
	Fondo      string
}

// planificarModelo decide Intro: el recomendado si ya está en la USB; si no, el mayor
// ya descargado que no lo supere (y el recomendado se baja en segundo plano si cabe).
// Sin ninguno aprovechable, el recomendado (descarga antes de arrancar).
func planificarModelo(recomendado string, enDisco map[string]bool, caben map[string]bool) planModelo {
	if enDisco[recomendado] {
		return planModelo{PorDefecto: recomendado}
	}
	mejor := ""
	for _, m := range catalogoModelos {
		if enDisco[m.ID] {
			mejor = m.ID
		}
		if m.ID == recomendado {
			break
		}
	}
	if mejor == "" {
		return planModelo{PorDefecto: recomendado}
	}
	p := planModelo{PorDefecto: mejor}
	if caben[recomendado] {
		p.Fondo = recomendado
	}
	return p
}

// menuModelos: lista el catálogo con lo que ya hay en la USB. Devuelve el elegido y si
// se aceptó con Intro (solo entonces se descarga el de fondo; EOF no lo dispara).
func menuModelos(entrada *bufio.Reader, plan planModelo, recomendado, motivo string, enDisco map[string]bool) (string, bool) {
	if enDisco == nil {
		fmt.Println(tr("\nElige el modelo de IA (se descarga una sola vez):", "\nChoose the AI model (downloaded only once):"))
	} else {
		fmt.Println(tr("\nModelo de IA para esta sesión:", "\nAI model for this session:"))
	}
	for i, m := range catalogoModelos {
		estado := ""
		if enDisco != nil {
			estado = tr("  [hay que descargarlo]", "  [needs download]")
			if enDisco[m.ID] {
				estado = tr("  [en la USB]", "  [on the USB]")
			} else if parte := descargaAMedias(m); parte > 0 {
				estado = fmt.Sprintf(tr("  [descargado %.0f%%]", "  [%.0f%% downloaded]"), parte*100)
			}
		}
		marca := ""
		if m.ID == recomendado {
			marca = tr("  <- recomendado", "  <- recommended")
		}
		fmt.Printf("  %d) %-7s %-42s %5.2f GB  %s%s%s\n", i+1, m.ID, m.Nombre, m.TamGB, m.Licencia, estado, marca)
	}
	intro := fmt.Sprintf(tr("Intro = %s, por %s", "Enter = %s, because of %s"), plan.PorDefecto, motivo)
	if plan.PorDefecto != recomendado {
		intro = fmt.Sprintf(tr("Intro = %s (ya en la USB)", "Enter = %s (already on the USB)"), plan.PorDefecto)
	}
	if plan.Fondo != "" {
		intro += fmt.Sprintf(tr(" y descargar %s mientras chateas, para el próximo arranque", " and download %s while you chat, for the next start"), plan.Fondo)
	}
	for intento := 0; intento < 3; intento++ {
		fmt.Printf(tr("Número o nombre [%s]: ", "Number or name [%s]: "), intro)
		resp, err := entrada.ReadString('\n')
		if err != nil && resp == "" {
			fmt.Println()
			return plan.PorDefecto, false
		}
		if strings.TrimSpace(resp) == "" {
			return plan.PorDefecto, true
		}
		if id, ok := interpretarEleccion(resp, plan.PorDefecto); ok {
			return id, false
		}
		fmt.Println(tr("Opción no válida.", "Invalid option."))
	}
	return plan.PorDefecto, false
}

// descargaAMedias: fracción ya bajada de un modelo interrumpido (0 = nada).
func descargaAMedias(m modeloCatalogo) float64 {
	fi, err := os.Stat(filepath.Join(downloadsDir, m.Archivo+".part"))
	if err != nil || m.TamGB <= 0 {
		return 0
	}
	return float64(fi.Size()) / (m.TamGB * 1e9)
}

// modelosEnDisco: qué modelos del catálogo están ya completos en data/models.
func modelosEnDisco() map[string]bool {
	r := map[string]bool{}
	for _, m := range catalogoModelos {
		if _, err := os.Stat(filepath.Join(modelsDir, m.Archivo)); err == nil {
			r[m.ID] = true
		}
	}
	return r
}

// resolverModelo deja la config con un modelo concreto y la guarda si ha cambiado.
// Con elegir_modelo=inicio muestra el menú en cada arranque según el equipo y la USB;
// devuelve el modelo que conviene bajar en segundo plano ("" = ninguno).
func resolverModelo(cfg *Config, entrada *bufio.Reader) (string, error) {
	fondo := ""
	modo := strings.ToLower(strings.TrimSpace(cfg.ElegirModelo))
	personal := strings.ToLower(strings.TrimSpace(cfg.Modelo)) == modeloPersonalizado
	if strings.TrimSpace(cfg.Modelo) == "" || (modo != "fijo" && !personal) {
		libre := 0.0
		if b, err := espacioLibre(baseDir); err == nil {
			libre = float64(b) / 1e9
		}
		nv := detectarNVIDIA()
		ram := memoriaTotalGB()
		// BRAINSTICK_HW=ram:vram simula otro equipo (pruebas del menú).
		if hw := os.Getenv("BRAINSTICK_HW"); hw != "" {
			if _, err := fmt.Sscanf(hw, "%f:%f", &ram, &nv.VRAMGB); err != nil {
				return "", fmt.Errorf("BRAINSTICK_HW=%q no es ram:vram: %w", hw, err)
			}
			logLinea("AVISO", "Equipo simulado por BRAINSTICK_HW="+hw)
		}
		enDisco := modelosEnDisco()
		caben := map[string]bool{}
		for _, m := range catalogoModelos {
			faltaGB := m.MinGB - m.TamGB*descargaAMedias(m)
			caben[m.ID] = libre <= 0 || libre >= faltaGB
		}
		ideal, motivo := recomendarModelo(ram, nv.VRAMGB, 0)
		rec := ajustarAUSB(ideal, enDisco, caben)
		if rec != ideal {
			motivo = fmt.Sprintf(tr("solo hay %.1f GB libres", "only %.1f GB free"), libre)
		}
		plan := planificarModelo(rec, enDisco, caben)
		logLinea("INFO", fmt.Sprintf("Modelo recomendado=%s (RAM %.1f GB, VRAM NVIDIA %.1f GB, disco libre %.1f GB, en la USB: %s)", rec, ram, nv.VRAMGB, libre, listaIDs(enDisco)))
		elegido, conIntro := menuModelos(entrada, plan, rec, motivo, enDisco)
		cfg.Modelo = elegido
		if conIntro && elegido == plan.PorDefecto {
			fondo = plan.Fondo
		}
		if rec != ideal {
			logLinea("INFO", fmt.Sprintf(tr("Para este equipo convendría el modelo %s, pero no cabe en la USB (%.1f GB libres)",
				"The %s model would suit this machine, but it does not fit on the USB drive (%.1f GB free)"), ideal, libre))
		}
		if cfg.Modelo == "grande" && nv.VRAMGB < 11.5 {
			logLinea("AVISO", tr("El modelo grande sin una GPU de 12 GB (y 32 GB de RAM) irá muy lento",
				"The large model without a 12 GB GPU (and 32 GB of RAM) will be very slow"))
		}
	}
	cambio, err := aplicarModelo(cfg)
	if err != nil {
		return "", err
	}
	if cambio {
		if err := escribirJSON(configPath, cfg); err != nil {
			return "", err
		}
	}
	logLinea("INFO", fmt.Sprintf(tr("Modelo: %s (%s)", "Model: %s (%s)"), cfg.Modelo, cfg.ModelFile))
	if modo == "fijo" {
		otrosModelosEnDisco(cfg.ModelFile)
	}
	return fondo, nil
}

// ajustarAUSB: el recomendado por hardware si ya está o cabe; si no, el mayor por
// debajo que esté o quepa (el ligero como último recurso).
func ajustarAUSB(ideal string, enDisco, caben map[string]bool) string {
	elegido := catalogoModelos[0].ID
	for _, m := range catalogoModelos {
		if enDisco[m.ID] || caben[m.ID] {
			elegido = m.ID
		}
		if m.ID == ideal {
			break
		}
	}
	return elegido
}

func listaIDs(ids map[string]bool) string {
	r := []string{}
	for _, m := range catalogoModelos {
		if ids[m.ID] {
			r = append(r, m.ID)
		}
	}
	if len(r) == 0 {
		return "-"
	}
	return strings.Join(r, ",")
}

// resultadoFondo: cómo terminó la descarga en segundo plano.
type resultadoFondo struct {
	Modelo    modeloCatalogo
	SHA256    string
	Err       error
	Cancelado bool
}

// descargarEnFondo baja y verifica un modelo del catálogo mientras se chatea. No toca
// el estado (lo anota quien recibe el resultado); si se cancela, el .part queda para
// reanudar en otro arranque.
func descargarEnFondo(ctx context.Context, id string) <-chan resultadoFondo {
	salida := make(chan resultadoFondo, 1)
	m, _ := buscarModelo(id)
	go func() {
		r := resultadoFondo{Modelo: m}
		defer func() { salida <- r }()
		destino := filepath.Join(modelsDir, m.Archivo)
		logLinea("INFO", fmt.Sprintf(tr("Descargando el modelo %s (%.1f GB) en segundo plano; podrás elegirlo en el próximo arranque",
			"Downloading the %s model (%.1f GB) in the background; you can pick it on the next start"), m.ID, m.TamGB))
		siguiente := 10.0
		r.Err = descargarCtx(ctx, m.URL, destino, m.ID, "", func(hecho, total int64, restanteS float64) {
			if pct := float64(hecho) / float64(total) * 100; pct >= siguiente {
				logLinea("INFO", fmt.Sprintf(tr("Descarga de %s: %.0f%% (quedan ~%.0f min)", "Download of %s: %.0f%% (~%.0f min left)"), m.ID, pct, restanteS/60))
				for siguiente <= pct {
					siguiente += 10
				}
			}
		})
		if ctx.Err() != nil {
			r.Cancelado, r.Err = true, nil
			return
		}
		if r.Err != nil {
			return
		}
		logLinea("INFO", fmt.Sprintf(tr("Comprobando la integridad de %s...", "Checking the integrity of %s..."), m.ID))
		real, err := sha256Archivo(destino)
		if err != nil {
			r.Err = err
			return
		}
		if real != m.SHA256 {
			os.Remove(destino)
			r.Err = fmt.Errorf(tr("el modelo %s descargado está corrupto (SHA256 incorrecto); se borró", "the downloaded %s model is corrupt (wrong SHA256); deleted"), m.ID)
			return
		}
		r.SHA256 = real
		logLinea("INFO", fmt.Sprintf(tr("Modelo %s descargado y comprobado: elígelo en el próximo arranque", "Model %s downloaded and verified: pick it on the next start"), m.ID))
	}()
	return salida
}

// cerrarDescargaFondo detiene la descarga (si sigue) y anota el modelo si quedó listo.
func cerrarDescargaFondo(cancelar context.CancelFunc, resultado <-chan resultadoFondo, st *State) {
	if resultado == nil {
		return
	}
	cancelar()
	r := <-resultado
	switch {
	case r.Cancelado:
		logLinea("INFO", fmt.Sprintf(tr("Descarga de %s en pausa (%.0f%%); seguirá en el próximo arranque", "Download of %s paused (%.0f%%); it will continue on the next start"), r.Modelo.ID, descargaAMedias(r.Modelo)*100))
	case r.Err != nil:
		logLinea("AVISO", tr("Descarga en segundo plano: ", "Background download: ")+r.Err.Error())
		registrarFallo(r.Err.Error())
	default:
		if err := registrarHuella(st, r.Modelo.Archivo, r.SHA256, filepath.Join(modelsDir, r.Modelo.Archivo)); err != nil {
			logLinea("AVISO", err.Error())
			return
		}
		if err := guardarEstado(st); err != nil {
			logLinea("AVISO", err.Error())
		}
	}
}

// otrosModelosEnDisco avisa de GGUF del catálogo que ya no se usan (modo fijo).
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
