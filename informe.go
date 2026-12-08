package main

// Mejora 8: informe de rendimiento del equipo para compartirlo (voluntario).
// Nada se envía solo: se genera un .md, se muestra y se abre el enlace de
// GitHub para que la persona lo pegue si quiere. La privacidad se garantiza
// en código: solo se recogen campos de una lista cerrada y después se sanea
// el texto (equipo, usuario, rutas, IP, MAC, correos, números de serie).

import (
	"bufio"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const (
	repoGitHub      = "golosw/brainstick"
	marcaInforme    = "<!-- brainstick-informe v1 -->"
	maxURLInforme   = 7000 // GitHub rechaza URLs muy largas; por encima se abre sin contenido
	informeQuitado  = "[quitado]"
	carpetaEquipos  = "docs/equipos"
	plantillaIssue  = "hardware_report.md"
	minArranquesCol = 2
)

// Claves obligatorias del informe (en inglés para que los informes sean uniformes).
var clavesInforme = []string{
	"OS", "CPU", "Threads", "RAM (GB)", "GPU", "VRAM (GB)", "GPU driver", "USB file system",
	"BrainStick", "llama.cpp", "Engine", "Context", "Context reason", "Model", "Model SHA256",
	"Generation (tk/s)", "Prompt (tk/s)", "Replies", "Tokens generated", "Context-limit errors", "Startup (s)", "Date",
}

var clavesNumericas = map[string]bool{
	"Threads": true, "RAM (GB)": true, "VRAM (GB)": true, "Context": true, "Generation (tk/s)": true,
	"Prompt (tk/s)": true, "Replies": true, "Tokens generated": true, "Context-limit errors": true, "Startup (s)": true,
}

var patronesPrivados = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\b[a-z]:\\[^\s|]*`),                            // rutas de Windows
	regexp.MustCompile(`\\\\[^\s|]+`),                                      // rutas de red \\equipo\recurso
	regexp.MustCompile(`(?i)(/home/|/users/|/root/|/media/|/mnt/)[^\s|]*`), // rutas de Unix con usuario
	regexp.MustCompile(`\b(\d{1,3}\.){3}\d{1,3}\b`),                        // IPv4
	regexp.MustCompile(`(?i)\b([0-9a-f]{2}[:-]){5}[0-9a-f]{2}\b`),          // MAC
	regexp.MustCompile(`(?i)\b[\w.+-]+@[\w-]+\.[\w.]+\b`),                  // correo
	regexp.MustCompile(`(?i)\b(serial|s/n|uuid)\b[^\n]*`),                  // números de serie declarados
}

type datosInforme struct {
	Fecha         time.Time
	Sistema       string
	CPU           string
	Hilos         int
	RAMGB         float64
	GPU           gpuInfo
	SistemaFich   string
	Version       string
	LlamaTag      string
	Motor         string
	Contexto      int
	RazonContexto string
	Modelo        string
	ModeloSHA     string
	Stats         Estadisticas
}

// sanearInforme sustituye cualquier dato identificable. prohibidos son
// cadenas concretas de este equipo (nombre del equipo, usuario, carpeta).
func sanearInforme(texto string, prohibidos []string) string {
	for _, p := range prohibidos {
		p = strings.TrimSpace(p)
		if len(p) < 3 {
			continue
		}
		texto = regexp.MustCompile(`(?i)`+regexp.QuoteMeta(p)).ReplaceAllString(texto, informeQuitado)
	}
	for _, re := range patronesPrivados {
		texto = re.ReplaceAllString(texto, informeQuitado)
	}
	return texto
}

func datosPrivadosLocales() []string {
	var v []string
	if h, err := os.Hostname(); err == nil {
		v = append(v, h)
	}
	if u, err := user.Current(); err == nil {
		v = append(v, u.Username, filepath.Base(u.Username), u.Name, u.HomeDir)
	}
	v = append(v, os.Getenv("USERNAME"), os.Getenv("USER"), os.Getenv("COMPUTERNAME"), os.Getenv("USERDOMAIN"), baseDir)
	return v
}

func fmtNum(f float64) string { return strconv.FormatFloat(f, 'f', 1, 64) }

// textoInforme devuelve el informe (lo que se comparte) sin la ayuda.
func textoInforme(d datosInforme) string {
	gpu, vram, driver := "none", "0", "-"
	if d.GPU.Disponible {
		gpu, vram, driver = d.GPU.Nombre, fmtNum(d.GPU.VRAMGB), d.GPU.Driver
	}
	campos := [][2]string{
		{"OS", d.Sistema}, {"CPU", d.CPU}, {"Threads", strconv.Itoa(d.Hilos)}, {"RAM (GB)", fmtNum(d.RAMGB)},
		{"GPU", gpu}, {"VRAM (GB)", vram}, {"GPU driver", driver}, {"USB file system", d.SistemaFich},
		{"BrainStick", d.Version}, {"llama.cpp", d.LlamaTag}, {"Engine", d.Motor},
		{"Context", strconv.Itoa(d.Contexto)}, {"Context reason", d.RazonContexto},
		{"Model", d.Modelo}, {"Model SHA256", d.ModeloSHA},
		{"Generation (tk/s)", fmtNum(d.Stats.TpsGeneracion())}, {"Prompt (tk/s)", fmtNum(d.Stats.TpsPrompt())},
		{"Replies", strconv.Itoa(d.Stats.Peticiones)}, {"Tokens generated", strconv.Itoa(d.Stats.TokensGenerados)},
		{"Context-limit errors", strconv.Itoa(d.Stats.ErroresContexto)}, {"Startup (s)", fmtNum(d.Stats.SegundosArranque)},
		{"Date", d.Fecha.Format("2006-01-02")},
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# BrainStick hardware report: %s / %s\n\n%s\n\n| Field | Value |\n|---|---|\n", d.CPU, gpu, marcaInforme)
	for _, c := range campos {
		v := strings.ReplaceAll(strings.TrimSpace(c[1]), "|", "/")
		if v == "" {
			v = "-"
		}
		fmt.Fprintf(&b, "| %s | %s |\n", c[0], v)
	}
	return b.String()
}

var reNoSlug = regexp.MustCompile(`[^a-z0-9]+`)

func nombreArchivoInforme(d datosInforme) string {
	gpu := "cpu-only"
	if d.GPU.Disponible {
		gpu = d.GPU.Nombre
	}
	slug := strings.Trim(reNoSlug.ReplaceAllString(strings.ToLower(d.CPU+"-"+gpu), "-"), "-")
	if len(slug) > 70 {
		slug = strings.Trim(slug[:70], "-")
	}
	return slug + "-" + d.Fecha.Format("20060102-1504") + ".md"
}

func urlsInforme(nombre, informe string) (pr, issue string) {
	pr = fmt.Sprintf("https://github.com/%s/new/main/%s?filename=%s", repoGitHub, carpetaEquipos, url.QueryEscape(nombre))
	if conValor := pr + "&value=" + url.QueryEscape(informe); len(conValor) <= maxURLInforme {
		pr = conValor
	}
	issue = fmt.Sprintf("https://github.com/%s/issues/new?template=%s&title=%s", repoGitHub, plantillaIssue,
		url.QueryEscape("Hardware report: "+strings.TrimSuffix(nombre, ".md")))
	return pr, issue
}

// ayudaInforme: instrucciones paso a paso, como comentario HTML al final del
// archivo (no se ven al publicarlo y la validación las ignora).
func ayudaInforme(nombre, urlPR, urlIssue string) string {
	return "\n<!--\n" + tr(
		"CÓMO COMPARTIRLO (opcional; no se ha enviado nada)\n"+
			"1. Revisa la tabla de arriba: solo hay datos del equipo y del rendimiento.\n"+
			"2. Abre este enlace (necesitas una cuenta de GitHub; GitHub te ofrece crear tu copia del repositorio):\n   "+urlPR+"\n"+
			"3. Si el contenido no aparece ya pegado, copia todo lo que hay encima de este comentario y pégalo.\n"+
			"   El nombre del archivo debe ser: "+nombre+"\n"+
			"4. Pulsa \"Propose changes\" y después \"Create pull request\".\n"+
			"Alternativa sin pull request: abre una incidencia y pega la tabla:\n   "+urlIssue+"\n",
		"HOW TO SHARE IT (optional; nothing has been sent)\n"+
			"1. Check the table above: it only holds machine and performance data.\n"+
			"2. Open this link (you need a GitHub account; GitHub offers to create your copy of the repository):\n   "+urlPR+"\n"+
			"3. If the content is not already filled in, copy everything above this comment and paste it.\n"+
			"   The file name must be: "+nombre+"\n"+
			"4. Click \"Propose changes\" and then \"Create pull request\".\n"+
			"Alternative without a pull request: open an issue and paste the table:\n   "+urlIssue+"\n") + "-->\n"
}

var reComentario = regexp.MustCompile(`(?s)<!--.*?-->`)

// validarInforme comprueba formato y privacidad de un informe recibido.
func validarInforme(texto string) []string {
	var errores []string
	if !strings.Contains(texto, marcaInforme) {
		errores = append(errores, "falta la marca "+marcaInforme)
	}
	cuerpo := reComentario.ReplaceAllString(texto, "")
	valores := map[string]string{}
	for _, l := range strings.Split(cuerpo, "\n") {
		partes := strings.Split(strings.Trim(strings.TrimSpace(l), "|"), "|")
		if len(partes) == 2 {
			valores[strings.TrimSpace(partes[0])] = strings.TrimSpace(partes[1])
		}
	}
	for _, k := range clavesInforme {
		v, ok := valores[k]
		switch {
		case !ok || v == "":
			errores = append(errores, "falta el campo "+k)
		case clavesNumericas[k]:
			if _, err := strconv.ParseFloat(v, 64); err != nil {
				errores = append(errores, fmt.Sprintf("%s no es un número: %q", k, v))
			}
		}
	}
	for _, re := range patronesPrivados {
		if m := re.FindString(cuerpo); m != "" {
			errores = append(errores, fmt.Sprintf("posible dato privado: %q", m))
		}
	}
	return errores
}

// validarInformes valida todos los .md de una carpeta salvo README.md (para la CI).
func validarInformes(dir string) int {
	archivos, err := filepath.Glob(filepath.Join(dir, "*.md"))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	malos, revisados := 0, 0
	for _, a := range archivos {
		if strings.EqualFold(filepath.Base(a), "README.md") {
			continue
		}
		revisados++
		b, err := os.ReadFile(a)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 2
		}
		if errs := validarInforme(string(b)); len(errs) > 0 {
			malos++
			for _, e := range errs {
				fmt.Printf("FALLO %s: %s\n", a, e)
			}
		} else {
			fmt.Printf("OK    %s\n", a)
		}
	}
	fmt.Printf("informes revisados=%d con_errores=%d\n", revisados, malos)
	if malos > 0 {
		return 1
	}
	return 0
}

// ofrecerColaboracion pregunta al cerrar y, si se acepta, genera el informe.
func ofrecerColaboracion(entrada *bufio.Reader, cfg *Config, st *State, d datosInforme) {
	if !cfg.RecordarColaboracion || st.Arranques < minArranquesCol || d.Stats.Peticiones == 0 {
		return
	}
	fmt.Print(tr("\n¿Quieres ayudar a mejorar BrainStick compartiendo el rendimiento de tu equipo? [S/n/x = no volver a preguntar] ",
		"\nWould you like to help improve BrainStick by sharing your machine's performance? [Y/n/x = never ask again] "))
	resp, err := entrada.ReadString('\n')
	if err != nil && resp == "" {
		fmt.Println()
		return
	}
	switch strings.ToLower(strings.TrimSpace(resp)) {
	case "", "s", "si", "sí", "y", "yes":
	case "x":
		cfg.RecordarColaboracion = false
		if err := escribirJSON(configPath, cfg); err != nil {
			logLinea("AVISO", tr("No pude guardar la preferencia: ", "Could not save the preference: ")+err.Error())
			return
		}
		logLinea("INFO", tr("No se volverá a preguntar (recordar_colaboracion=false en data\\config.json)",
			"Will not ask again (recordar_colaboracion=false in data\\config.json)"))
		return
	default:
		return
	}
	informe := sanearInforme(textoInforme(d), datosPrivadosLocales())
	nombre := nombreArchivoInforme(d)
	urlPR, urlIssue := urlsInforme(nombre, informe)
	destino := filepath.Join(dataDir, "informe-"+d.Fecha.Format("2006-01-02-1504")+".md")
	if err := os.WriteFile(destino, []byte(informe+ayudaInforme(nombre, urlPR, urlIssue)), 0o644); err != nil {
		logLinea("AVISO", tr("No pude guardar el informe: ", "Could not save the report: ")+err.Error())
		return
	}
	if errs := validarInforme(informe); len(errs) > 0 {
		logLinea("AVISO", tr("El informe generado no pasa la validación: ", "The generated report fails validation: ")+strings.Join(errs, "; "))
	}
	fmt.Println("\n" + informe)
	logLinea("INFO", tr("Informe guardado en ", "Report saved to ")+destino+tr(" (no se ha enviado nada)", " (nothing has been sent)"))
	logLinea("INFO", tr("Para compartirlo, sigue los pasos del final del archivo. Enlace: ", "To share it, follow the steps at the end of the file. Link: ")+urlCorta(urlPR))
	abrirEnSistema(dataDir)
	abrirEnSistema(urlPR)
	if os.Getenv("BRAINSTICK_EN_TERMINAL") != "" {
		// Ventana propia (Linux, doble clic): se cierra sola al salir, y el informe y el enlace
		// se perderían antes de leerlos.
		fmt.Print(tr("\nPulsa Enter para cerrar...", "\nPress Enter to close..."))
		entrada.ReadString('\n')
	}
}

// abrirEnSistema abre una carpeta o URL con el programa por defecto, sin
// pasar por cmd.exe (que interpretaría los & de la URL).
// urlCorta quita el contenido (&value=...) para mostrar el enlace en consola.
func urlCorta(u string) string {
	if i := strings.Index(u, "&value="); i >= 0 {
		return u[:i]
	}
	return u
}

func abrirEnSistema(destino string) {
	var err error
	switch {
	case runtime.GOOS == "windows" && strings.HasPrefix(destino, "http"):
		err = execStart("rundll32", "url.dll,FileProtocolHandler", destino)
	case runtime.GOOS == "windows":
		err = execStart("explorer", destino)
	default:
		err = execStart("xdg-open", destino)
	}
	if err != nil {
		logLinea("AVISO", tr("No pude abrir ", "Could not open ")+urlCorta(destino)+": "+err.Error())
	}
}

func execStart(nombre string, args ...string) error {
	exe, err := exec.LookPath(nombre)
	if err != nil {
		return err
	}
	cmd := exec.Command(exe, args...)
	separarProceso(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait()
	return nil
}
