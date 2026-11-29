package main

// Analiza en vivo la salida de llama-server (formato verificado con b12843):
// rendimiento por respuesta, uso de contexto, errores de límite de contexto y
// resumen de la sesión al cerrar. También limita el tamaño de server.log.

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"sync"
	"time"
)

const maxServerLogBytes = 20 << 20 // 20 MiB por sesión; la anterior se guarda como server.prev.log

var (
	reCtxSlot    = regexp.MustCompile(`n_ctx_slot = (\d+)`)
	rePromptEval = regexp.MustCompile(`prompt eval time =\s*([\d.]+) ms /\s*(\d+) tokens.*?([\d.]+) tokens per second`)
	reEval       = regexp.MustCompile(`\|\s+eval time =\s*([\d.]+) ms /\s*(\d+) tokens.*?([\d.]+) tokens per second`)
	reRelease    = regexp.MustCompile(`release: .*stop processing: n_tokens = (\d+)`)
	reExcede     = regexp.MustCompile(`request \((\d+) tokens\) exceeds the available context size \((\d+) tokens\)`)
)

type medida struct {
	ms     float64
	tokens int
	tps    float64
}

// Estadisticas de una sesión; exportables para el informe de equipo (mejora 8).
type Estadisticas struct {
	Peticiones       int
	TokensGenerados  int
	MsGeneracion     float64
	TokensPrompt     int
	MsPrompt         float64
	ErroresContexto  int
	ContextoPedido   int
	ContextoReal     int
	RazonContexto    string
	Motor            string
	Inicio           time.Time
	SegundosArranque float64
}

func (e Estadisticas) TpsGeneracion() float64 {
	if e.MsGeneracion <= 0 {
		return 0
	}
	return float64(e.TokensGenerados) / (e.MsGeneracion / 1000)
}

func (e Estadisticas) TpsPrompt() float64 {
	if e.MsPrompt <= 0 {
		return 0
	}
	return float64(e.TokensPrompt) / (e.MsPrompt / 1000)
}

type analizadorServidor struct {
	mu        sync.Mutex
	archivo   io.Writer
	escritos  int64
	limite    int64
	cortado   bool
	pendiente []byte
	prompt    *medida
	gen       *medida
	stats     Estadisticas
	avisar    func(nivel, msg string)
}

func nuevoAnalizador(archivo io.Writer, limite int64, ctxPedido int, razon, motor string, avisar func(nivel, msg string)) *analizadorServidor {
	return &analizadorServidor{
		archivo: archivo,
		limite:  limite,
		avisar:  avisar,
		stats: Estadisticas{
			ContextoPedido: ctxPedido,
			ContextoReal:   ctxPedido,
			RazonContexto:  razon,
			Motor:          motor,
			Inicio:         time.Now(),
		},
	}
}

// Write recibe stdout+stderr del servidor. Nunca devuelve error: un fallo al
// escribir server.log no debe tumbar el servidor, pero se avisa una vez.
func (a *analizadorServidor) Write(p []byte) (int, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.cortado {
		resto := a.limite - a.escritos
		trozo := p
		if int64(len(trozo)) > resto {
			trozo = trozo[:resto]
		}
		n, err := a.archivo.Write(trozo)
		a.escritos += int64(n)
		if err != nil {
			a.cortado = true
			a.avisar("AVISO", tr("No pude seguir escribiendo server.log: ", "Could not keep writing server.log: ")+err.Error())
		} else if a.escritos >= a.limite {
			a.cortado = true
			fmt.Fprintf(a.archivo, "\n[brainstick] server.log alcanzó %d MiB; se deja de escribir (el análisis sigue)\n", a.limite>>20)
			a.avisar("AVISO", fmt.Sprintf(tr("server.log alcanzó %d MiB; se deja de guardar el resto de esta sesión", "server.log reached %d MiB; the rest of this session is not saved"), a.limite>>20))
		}
	}
	a.pendiente = append(a.pendiente, p...)
	for {
		i := bytes.IndexByte(a.pendiente, '\n')
		if i < 0 {
			break
		}
		a.procesarLinea(string(bytes.TrimRight(a.pendiente[:i], "\r")))
		a.pendiente = a.pendiente[i+1:]
	}
	if len(a.pendiente) > 64<<10 { // línea absurda sin salto: no acumular sin límite
		a.pendiente = a.pendiente[:0]
	}
	return len(p), nil
}

func atof(s string) float64 { f, _ := strconv.ParseFloat(s, 64); return f }
func atoi(s string) int     { n, _ := strconv.Atoi(s); return n }

func (a *analizadorServidor) procesarLinea(linea string) {
	if m := reCtxSlot.FindStringSubmatch(linea); m != nil {
		real := atoi(m[1])
		a.stats.ContextoReal = real
		if real < a.stats.ContextoPedido {
			a.avisar("AVISO", fmt.Sprintf(tr(
				"El servidor redujo el contexto a %d tokens (se pidieron %d): el modelo no admite más",
				"The server reduced the context to %d tokens (%d requested): the model does not support more"),
				real, a.stats.ContextoPedido))
		}
		return
	}
	if m := rePromptEval.FindStringSubmatch(linea); m != nil {
		a.prompt = &medida{atof(m[1]), atoi(m[2]), atof(m[3])}
		return
	}
	if m := reEval.FindStringSubmatch(linea); m != nil {
		a.gen = &medida{atof(m[1]), atoi(m[2]), atof(m[3])}
		return
	}
	if m := reRelease.FindStringSubmatch(linea); m != nil {
		if a.gen == nil { // release sin tiempos: petición cancelada o rechazada
			a.prompt = nil
			return
		}
		usado := atoi(m[1])
		a.stats.Peticiones++
		a.stats.TokensGenerados += a.gen.tokens
		a.stats.MsGeneracion += a.gen.ms
		msg := fmt.Sprintf(tr("Respuesta: %d tokens a %.1f tk/s", "Reply: %d tokens at %.1f tk/s"), a.gen.tokens, a.gen.tps)
		if a.prompt != nil {
			a.stats.TokensPrompt += a.prompt.tokens
			a.stats.MsPrompt += a.prompt.ms
			msg += fmt.Sprintf(tr(" · lectura %d tokens a %.1f tk/s", " · prompt %d tokens at %.1f tk/s"), a.prompt.tokens, a.prompt.tps)
		}
		if a.stats.ContextoReal > 0 {
			msg += fmt.Sprintf(tr(" · contexto %d/%d (%d%%)", " · context %d/%d (%d%%)"), usado, a.stats.ContextoReal, usado*100/a.stats.ContextoReal)
		}
		a.avisar("INFO", msg)
		if a.stats.ContextoReal > 0 && usado*100/a.stats.ContextoReal >= 90 {
			a.avisar("AVISO", tr("El chat casi llena el contexto: empieza un chat nuevo pronto",
				"The chat has almost filled the context: start a new chat soon"))
		}
		a.prompt, a.gen = nil, nil
		return
	}
	if m := reExcede.FindStringSubmatch(linea); m != nil {
		a.stats.ErroresContexto++
		a.avisar("AVISO", fmt.Sprintf(tr(
			"Límite de contexto: la petición necesita %s tokens y solo hay %s (elegido %d por: %s). Empieza un chat nuevo o sube \"contexto\" en data\\config.json (con contexto_auto=false)",
			"Context limit: the request needs %s tokens but only %s are available (chosen %d because: %s). Start a new chat or raise \"contexto\" in data\\config.json (with contexto_auto=false)"),
			m[1], m[2], a.stats.ContextoPedido, a.stats.RazonContexto))
	}
}

func (a *analizadorServidor) Estadisticas() Estadisticas {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.stats
}

// resumenSesion devuelve las líneas del resumen al cerrar.
func resumenSesion(e Estadisticas, gpu gpuInfo) []string {
	dur := time.Since(e.Inicio).Round(time.Second)
	lineas := []string{
		fmt.Sprintf(tr("Resumen de la sesión (%s): %d respuestas, %d tokens generados",
			"Session summary (%s): %d replies, %d tokens generated"), dur, e.Peticiones, e.TokensGenerados),
	}
	if e.Peticiones > 0 {
		lineas = append(lineas, fmt.Sprintf(tr("Velocidad media: generación %.1f tk/s · lectura del prompt %.1f tk/s",
			"Average speed: generation %.1f tk/s · prompt reading %.1f tk/s"), e.TpsGeneracion(), e.TpsPrompt()))
	}
	if e.ErroresContexto > 0 {
		lineas = append(lineas, fmt.Sprintf(tr("Errores por límite de contexto: %d", "Context-limit errors: %d"), e.ErroresContexto))
	}
	gpuTxt := gpu.Razon
	if gpu.Disponible {
		gpuTxt = fmt.Sprintf("%s, %.0f GB VRAM, driver %s", gpu.Nombre, gpu.VRAMGB, gpu.Driver)
	}
	lineas = append(lineas, fmt.Sprintf(tr("Equipo: motor %s · contexto %d · arranque %.0f s · CPU %s (%d hilos) · RAM %.1f GB · GPU %s",
		"Machine: engine %s · context %d · startup %.0f s · CPU %s (%d threads) · RAM %.1f GB · GPU %s"),
		e.Motor, e.ContextoReal, e.SegundosArranque, nombreCPU(), runtime.NumCPU(), memoriaTotalGB(), gpuTxt))
	return lineas
}

// abrirServerLog guarda el log de la sesión anterior y abre uno nuevo.
func abrirServerLog(dir string) (*os.File, error) {
	actual := filepath.Join(dir, "server.log")
	if existe(actual) {
		previo := filepath.Join(dir, "server.prev.log")
		os.Remove(previo)
		if err := os.Rename(actual, previo); err != nil {
			return nil, fmt.Errorf(tr("no pude rotar server.log: %w", "could not rotate server.log: %w"), err)
		}
	}
	return os.Create(actual)
}
