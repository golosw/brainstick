// Lanzador portátil de Nemotron local con llama.cpp.
// Sin dependencias externas: solo biblioteca estándar de Go.
//
// Uso:
//
//	BrainStick.exe          instala si falta y abre el chat
//	BrainStick.exe diag     autodiagnóstico (no descarga el modelo)
//	BrainStick.exe selftest pruebas locales sin internet
package main

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const notasConfig = "schema 5: modelo=ligero|normal|grande|personalizado (último usado; vacío = menú; personalizado usa model_url/model_sha256/model_min_gb); elegir_modelo=inicio (menú en cada arranque según el equipo, acumula modelos en la USB) | fijo; contexto_auto ajusta -c según VRAM/RAM; modo_gpu=auto (CUDA 12.4 con driver>=551; si no, Vulkan; si no, CPU) | cpu | vulkan."

const (
	userAgent            = "brainstick/2.0"
	hashModeloConfirmado = "c8af2b8aea10a690a1d9491db744a9446660173cb38fc489612b556615a69612"
)

type Config struct {
	Notas  string `json:"_notas"`
	Schema int    `json:"schema"`
	// Modelo: ligero | normal | grande (catálogo con hash fijado) | personalizado
	// (usa model_url/model_file/model_sha256/model_min_gb). Vacío = menú (mejora 4).
	Modelo string `json:"modelo"`
	// ElegirModelo: inicio (menú en cada arranque, según el equipo) | fijo (schema 5).
	ElegirModelo    string   `json:"elegir_modelo"`
	ModelURL        string   `json:"model_url"`
	ModelFile       string   `json:"model_file"`
	ModelSHA256     string   `json:"model_sha256"`
	ModelMinGB      float64  `json:"model_min_gb"`
	LlamaAPI        string   `json:"llama_api"`
	LlamaTag        string   `json:"llama_tag"`
	AssetKeywords   []string `json:"asset_keywords"`
	ModoGPU         string   `json:"modo_gpu"`
	CUDAMinDriver   int      `json:"cuda_min_driver"`
	ContextoAuto    bool     `json:"contexto_auto"`
	ContextoMaxAuto int      `json:"contexto_max_auto"` // tope del modo auto (0 = 131072)
	Contexto        int      `json:"contexto"`
	// Temperatura: muestreo por defecto del servidor (--temp). Por defecto 0.3; null = la del modelo.
	Temperatura *float64 `json:"temperatura"`
	// PromptBase: mensaje de sistema por defecto de la interfaz web (--webui-config). "" = ninguno.
	PromptBase string `json:"prompt_base"`
	// Red: "local" (por defecto, solo 127.0.0.1) | "lan" (escucha en todas las interfaces, mismo puerto, exige clave).
	Red string `json:"red"`
	// APIKey: clave de la API en modo lan (Bearer / x-api-key). Vacía en lan = se genera y se guarda aquí.
	APIKey          string `json:"api_key"`
	PuertoInicial   int    `json:"puerto_inicial"`
	EsperaServidorS int    `json:"espera_servidor_s"`
	Idioma          string `json:"idioma"`
	// RecordarColaboracion: ofrecer el informe de equipo al cerrar (mejora 8).
	RecordarColaboracion bool `json:"recordar_colaboracion"`
	// AutoUpdate: preguntar (por defecto) / auto / off (mejora 6).
	AutoUpdate string `json:"auto_update"`
	// cerrar_residentes: preguntar (por defecto) | auto | off. Motores llama.cpp/Ollama ya en marcha.
	CerrarResidentes string `json:"cerrar_residentes"`
	UpdateAPI        string `json:"update_api"`
}

type State struct {
	EngineOK       bool   `json:"engine_ok"`
	EngineVersion  string `json:"engine_version"`
	EnginePath     string `json:"engine_path"`
	CPUEngineOK    bool   `json:"cpu_engine_ok"`
	CUDAEngineOK   bool   `json:"cuda_engine_ok"`
	VulkanEngineOK bool   `json:"vulkan_engine_ok"`
	ModelOK        bool   `json:"model_ok"`
	ModelSHA256    string `json:"model_sha256"`
	// ModeloArchivo: a qué archivo corresponde ModelSHA256 (vacío = modelo.gguf antiguo).
	ModeloArchivo string `json:"modelo_archivo"`
	// Huella (tamaño + fecha) del modelo cuando se verificó su hash: si no ha
	// cambiado, no se vuelve a leer entero en cada arranque (20 GB = minutos).
	ModeloTam   int64 `json:"modelo_tam"`
	ModeloMtime int64 `json:"modelo_mtime"`
	// Verificados: huella de cada GGUF comprobado (la USB puede acumular varios).
	Verificados map[string]huellaModelo `json:"modelos_verificados,omitempty"`
	Arranques   int                     `json:"arranques"`
}

type huellaModelo struct {
	SHA256 string `json:"sha256"`
	Tam    int64  `json:"tam"`
	Mtime  int64  `json:"mtime"`
}

type Asset struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
}

type Release struct {
	TagName string  `json:"tag_name"`
	Assets  []Asset `json:"assets"`
}

type sondaResultado struct {
	Metodo   string `json:"metodo"`
	HTTP     int    `sondeo:"http" json:"http"`
	Tipo     string `json:"tipo"`
	Longitud string `json:"longitud"`
	Cuerpo   string `json:"cuerpo"`
	Error    string `json:"error"`
}

// version se fija al compilar: -ldflags "-X main.version=vX.Y.Z" (la release lo hace sola).
var version = "dev"

var (
	baseDir, dataDir, engineDir, enginesRoot, modelsDir, downloadsDir, logsDir string
	configPath, statePath, logPath                                             string
	cliente                                                                    *http.Client
)

const promptBaseDefecto = "Responde de forma breve, directa y útil. Antes de responder, identifica mi objetivo real y, si hay ambigüedad relevante, haz una sola pregunta concreta en vez de suponerlo."

func configPorDefecto() Config {
	tempDefecto := 0.3
	return Config{
		Temperatura:          &tempDefecto,
		PromptBase:           promptBaseDefecto,
		Red:                  "preguntar",
		Notas:                notasConfig,
		Schema:               5,
		ElegirModelo:         "inicio",
		ModelURL:             "https://huggingface.co/nvidia/NVIDIA-Nemotron-3.5-Bolt-E4B-4GB/resolve/main/Nemotron-3.5-Bolt-E4B-Q4_K_M.gguf",
		ModelFile:            "modelo.gguf",
		ModelSHA256:          "",
		ModelMinGB:           7.0,
		LlamaAPI:             "https://api.github.com/repos/ggml-org/llama.cpp/releases",
		LlamaTag:             "b12843",
		AssetKeywords:        []string{"win", "x64", "cpu"},
		ModoGPU:              "auto",
		CUDAMinDriver:        551,
		ContextoAuto:         true,
		Contexto:             8192,
		PuertoInicial:        8080,
		EsperaServidorS:      180,
		CerrarResidentes:     "preguntar",
		Idioma:               "auto",
		RecordarColaboracion: true,
		AutoUpdate:           "preguntar",
		UpdateAPI:            "https://api.github.com/repos/golosw/brainstick/releases/latest",
	}
}

func inicializar() error {
	if override := os.Getenv("BRAINSTICK_BASE"); override != "" {
		baseDir = override
	} else {
		exe, err := os.Executable()
		if err != nil {
			return fmt.Errorf(tr("no puedo resolver la ruta del ejecutable: %w", "cannot resolve the executable path: %w"), err)
		}
		baseDir = filepath.Dir(exe)
	}
	dataDir = filepath.Join(baseDir, "data")
	engineDir = filepath.Join(dataDir, "engine")
	enginesRoot = filepath.Join(dataDir, "engines")
	modelsDir = filepath.Join(dataDir, "models")
	downloadsDir = filepath.Join(dataDir, "downloads")
	logsDir = filepath.Join(dataDir, "logs")
	configPath = filepath.Join(dataDir, "config.json")
	statePath = filepath.Join(dataDir, "state.json")
	logPath = filepath.Join(logsDir, "lanzador.log")
	idiomaActual = resolverIdioma(os.Getenv("BRAINSTICK_LANG"), "", idiomaSistema())
	cliente = &http.Client{Transport: &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		ResponseHeaderTimeout: 30 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
	}}
	return nil
}

func asegurarDirs() error {
	for _, d := range []string{dataDir, engineDir, enginesRoot, modelsDir, downloadsDir, logsDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return fmt.Errorf(tr("no puedo crear %s: %w", "cannot create %s: %w"), d, err)
		}
	}
	return nil
}

var logMu sync.Mutex

// entrada: un solo lector de la consola para no perder lo ya leído en búfer.
var entrada = bufio.NewReader(os.Stdin)

func logLinea(nivel, msg string) {
	logMu.Lock()
	defer logMu.Unlock()
	if nivel == "AVISO" {
		nivel = tr("AVISO", "WARN")
	}
	linea := fmt.Sprintf("%s [%s] %s", time.Now().Format("2006-01-02 15:04:05"), nivel, msg)
	fmt.Println(linea)
	if f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644); err == nil {
		fmt.Fprintln(f, linea)
		f.Close()
	}
}

func descargasDir() string {
	if v := os.Getenv("BRAINSTICK_DOWNLOADS"); v != "" {
		return v
	}
	if v := os.Getenv("XDG_DOWNLOAD_DIR"); v != "" {
		return v
	}
	if v := os.Getenv("USERPROFILE"); v != "" && runtime.GOOS == "windows" {
		return filepath.Join(v, "Downloads")
	}
	if runtime.GOOS == "android" || runtime.GOOS == "linux" {
		if _, err := os.Stat("/sdcard/Download"); err == nil {
			return "/sdcard/Download"
		}
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Downloads")
}

func logFallosPath() string {
	if v := os.Getenv("BRAINSTICK_ERROR_LOG"); v != "" {
		return v
	}
	return filepath.Join(descargasDir(), "brainstick-error.log")
}

func registrarFallo(msg string) {
	dest := logFallosPath()
	contenido := fmt.Sprintf("%s [brainstick] %s\n", time.Now().Format("2006-01-02 15:04:05"), msg)
	if err := os.WriteFile(dest, []byte(contenido), 0o644); err != nil {
		logLinea("ERROR", tr("no se pudo escribir el log de fallos: ", "could not write the error log: ")+err.Error())
	}
}

func fallo(msg string) {
	logLinea("ERROR", msg)
	registrarFallo(msg)
	if (runtime.GOOS == "windows" || os.Getenv("BRAINSTICK_EN_TERMINAL") != "") && os.Getenv("BRAINSTICK_NO_PAUSE") == "" {
		fmt.Print(tr("\nPulsa Enter para salir...", "\nPress Enter to exit..."))
		entrada.ReadString('\n')
	}
	os.Exit(1)
}

func leerJSON(path string, dest any) error {
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, dest); err != nil {
		return fmt.Errorf(tr("%s no es JSON válido: %w", "%s is not valid JSON: %w"), filepath.Base(path), err)
	}
	return nil
}

func escribirJSON(path string, valor any) error {
	b, err := json.MarshalIndent(valor, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(b, '\n'), 0o644)
}

func cargarConfig() (Config, error) {
	cfg := configPorDefecto()
	if _, err := os.Stat(configPath); errors.Is(err, os.ErrNotExist) {
		if err := escribirJSON(configPath, cfg); err != nil {
			return cfg, err
		}
		logLinea("INFO", tr("Config creada en ", "Config created at ")+configPath)
		return cfg, nil
	}
	if err := leerJSON(configPath, &cfg); err != nil {
		return cfg, err
	}
	migrada := false
	if cfg.Schema < 2 {
		if cfg.Contexto == 4096 {
			cfg.Contexto = 8192
		}
		cfg.Schema = 2
		migrada = true
	}
	if cfg.Schema < 3 {
		cfg.ContextoAuto = true
		cfg.Schema = 3
		migrada = true
	}
	if cfg.Schema < 4 {
		_, errArchivo := os.Stat(filepath.Join(modelsDir, cfg.ModelFile))
		if strings.TrimSpace(cfg.Modelo) == "" {
			cfg.Modelo = modeloTrasMigrar(cfg, errArchivo == nil)
		}
		cfg.Schema = 4
		migrada = true
	}
	if cfg.Schema < 5 {
		if strings.TrimSpace(cfg.ElegirModelo) == "" {
			cfg.ElegirModelo = "inicio"
		}
		cfg.Schema = 5
		migrada = true
	}
	if migrada {
		cfg.Notas = notasConfig
		if err := escribirJSON(configPath, cfg); err != nil {
			return cfg, err
		}
		logLinea("INFO", tr("Config migrada a schema ", "Config migrated to schema ")+fmt.Sprint(cfg.Schema)+" (contexto_auto="+fmt.Sprint(cfg.ContextoAuto)+")")
	}
	return cfg, nil
}

func guardarEstado(st *State) error {
	return escribirJSON(statePath, st)
}

func sha256Archivo(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func urlAPI(cfg Config) string {
	base := strings.TrimRight(cfg.LlamaAPI, "/")
	if strings.TrimSpace(cfg.LlamaTag) != "" {
		return base + "/tags/" + strings.TrimSpace(cfg.LlamaTag)
	}
	return base + "?per_page=10"
}

func nuevoRequerimiento(url string) (*http.Request, error) {
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	return req, nil
}

func obtenerReleases(cfg Config) ([]Release, error) {
	req, err := nuevoRequerimiento(urlAPI(cfg))
	if err != nil {
		return nil, err
	}
	resp, err := cliente.Do(req)
	if err != nil {
		return nil, fmt.Errorf(tr("no pude consultar GitHub (%w). ¿Hay internet?", "could not reach GitHub (%w). Is there an internet connection?"), err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf(tr("GitHub respondió HTTP %d", "GitHub answered HTTP %d"), resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	var lista []Release
	if err := json.Unmarshal(b, &lista); err == nil && len(lista) > 0 {
		return lista, nil
	}
	var uno Release
	if err := json.Unmarshal(b, &uno); err == nil && len(uno.Assets) > 0 {
		return []Release{uno}, nil
	}
	return nil, errors.New("GitHub devolvió una lista de releases vacía")
}

func elegirPorClaves(rel Release, requiere, excluye []string) (Asset, bool) {
	for _, a := range rel.Assets {
		nombre := strings.ToLower(a.Name)
		if !esPaquete(nombre) {
			continue
		}
		valido := true
		for _, k := range excluye {
			if strings.Contains(nombre, strings.ToLower(k)) {
				valido = false
				break
			}
		}
		if !valido {
			continue
		}
		for _, k := range requiere {
			if !strings.Contains(nombre, strings.ToLower(k)) {
				valido = false
				break
			}
		}
		if valido {
			return a, true
		}
	}
	return Asset{}, false
}

// esPaquete: los paquetes de llama.cpp son .zip en Windows y .tar.gz en Linux.
// goosAsset: sistema para el que se eligen paquetes; variable para poder probar ambos en el selftest.
var goosAsset = runtime.GOOS

func esPaquete(nombre string) bool {
	n := strings.ToLower(nombre)
	return strings.HasSuffix(n, ".zip") || strings.HasSuffix(n, ".tar.gz")
}

// claveSO: fragmento del nombre de asset de llama.cpp según el sistema.
func claveSO() string {
	if goosAsset == "windows" {
		return "win"
	}
	return "ubuntu"
}

func nombreServer() string {
	if goosAsset == "windows" {
		return "llama-server.exe"
	}
	return "llama-server"
}

// palabrasCPU: palabras del asset CPU. En Linux, las de Windows por defecto no valen
// (el asset es llama-bXXXX-bin-ubuntu-x64.tar.gz, sin "cpu"); si el usuario las
// personalizó, se respetan tal cual.
func palabrasCPU(cfg Config) []string {
	if goosAsset != "windows" && strings.Join(cfg.AssetKeywords, ",") == "win,x64,cpu" {
		return []string{"ubuntu", "x64"}
	}
	return cfg.AssetKeywords
}

func elegirAssets(rel Release, cfg Config, variant string) []Asset {
	if variant == "cuda12" {
		// Windows: CUDA 12.4; Linux: CUDA 12.8 (los paquetes que publica llama.cpp). Binario + runtime.
		cv := "cuda-12.4"
		if goosAsset != "windows" {
			cv = "cuda-12.8"
		}
		resultado := []Asset{}
		bin, okBin := elegirPorClaves(rel, []string{cv, claveSO(), "x64"}, []string{"cudart", "arm64"})
		rt, okRT := elegirPorClaves(rel, []string{"cudart", cv, claveSO(), "x64"}, []string{"arm64"})
		if okBin {
			resultado = append(resultado, bin)
		}
		if okRT {
			resultado = append(resultado, rt)
		}
		return resultado
	}
	if variant == "vulkan" {
		if a, ok := elegirPorClaves(rel, []string{"vulkan", claveSO(), "x64"}, []string{"arm64"}); ok {
			return []Asset{a}
		}
		return nil
	}
	cpu, ok := elegirPorClaves(rel, palabrasCPU(cfg), []string{"cuda", "vulkan", "rocm", "sycl", "openvino"})
	if ok {
		return []Asset{cpu}
	}
	return nil
}

func elegirAsset(rel Release, cfg Config, variant string) (Asset, bool) {
	assets := elegirAssets(rel, cfg, variant)
	if len(assets) == 0 {
		return Asset{}, false
	}
	return assets[0], true
}

// progresoDescarga recibe bytes hechos, total (0 = desconocido) y segundos restantes.
type progresoDescarga func(hecho, total int64, restanteS float64)

func descargar(url, dest, etiqueta, partePersonalizada string) error {
	err := descargarCtx(context.Background(), url, dest, etiqueta, partePersonalizada, func(hecho, total int64, restanteS float64) {
		fmt.Printf(tr("\r%s: %5.1f%%  quedan ~%.0f min   ", "\r%s: %5.1f%%  ~%.0f min left   "), etiqueta, float64(hecho)/float64(total)*100, restanteS/60)
	})
	fmt.Println()
	return err
}

// descargarCtx: descarga reanudable (archivo .part) que se puede cancelar; el .part
// se conserva para continuar en otro arranque.
func descargarCtx(ctx context.Context, url, dest, etiqueta, partePersonalizada string, progreso progresoDescarga) error {
	parte := partePersonalizada
	if parte == "" {
		parte = filepath.Join(downloadsDir, filepath.Base(dest)+".part")
	}
	if err := os.MkdirAll(filepath.Dir(parte), 0o755); err != nil {
		return err
	}
	inicio := int64(0)
	if st, err := os.Stat(parte); err == nil {
		inicio = st.Size()
	}
	hacerReq := func(conRange bool) (*http.Response, error) {
		req, err := nuevoRequerimiento(url)
		if err != nil {
			return nil, err
		}
		req = req.WithContext(ctx)
		if conRange && inicio > 0 {
			req.Header.Set("Range", fmt.Sprintf("bytes=%d-", inicio))
		}
		return cliente.Do(req)
	}
	resp, err := hacerReq(inicio > 0)
	if err != nil {
		return fmt.Errorf(tr("fallo de descarga de %s: %w. Vuelve a ejecutar para reanudar", "download of %s failed: %w. Run again to resume"), etiqueta, err)
	}
	if inicio > 0 && resp.StatusCode != http.StatusPartialContent {
		logLinea("AVISO", etiqueta+": el servidor ignoró Range; se reinicia la descarga")
		resp.Body.Close()
		os.Remove(parte)
		inicio = 0
		resp, err = hacerReq(false)
		if err != nil {
			return fmt.Errorf(tr("fallo de descarga de %s: %w", "download of %s failed: %w"), etiqueta, err)
		}
	}
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
		resp.Body.Close()
		return fmt.Errorf(tr("descarga de %s: HTTP %d", "download of %s: HTTP %d"), etiqueta, resp.StatusCode)
	}
	total := int64(0)
	if resp.ContentLength > 0 {
		total = resp.ContentLength + inicio
	}
	modo := os.O_CREATE | os.O_WRONLY | os.O_TRUNC
	if inicio > 0 {
		modo = os.O_CREATE | os.O_WRONLY | os.O_APPEND
	}
	f, err := os.OpenFile(parte, modo, 0o644)
	if err != nil {
		resp.Body.Close()
		return err
	}
	hecho, t0, ultimo := inicio, time.Now(), time.Time{}
	buf := make([]byte, 1<<20)
	leido := 0
	for {
		leido, err = resp.Body.Read(buf)
		if leido > 0 {
			if _, werr := f.Write(buf[:leido]); werr != nil {
				f.Close()
				resp.Body.Close()
				return werr
			}
			hecho += int64(leido)
			ahora := time.Now()
			if total > 0 && ahora.Sub(ultimo) >= time.Second {
				vel := float64(hecho-inicio) / ahora.Sub(t0).Seconds()
				progreso(hecho, total, float64(total-hecho)/vel)
				ultimo = ahora
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				err = nil
			}
			break
		}
	}
	f.Close()
	resp.Body.Close()
	if err != nil {
		return fmt.Errorf(tr("fallo de descarga de %s: %w. Vuelve a ejecutar para reanudar", "download of %s failed: %w. Run again to resume"), etiqueta, err)
	}
	if parte != dest {
		os.Remove(dest)
		if err := os.Rename(parte, dest); err != nil {
			return err
		}
	}
	return nil
}

func encontrarServer(dir string) string {
	encontrado := ""
	filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		nombre := strings.ToLower(filepath.Base(path))
		if nombre == "llama-server.exe" || nombre == "llama-server" {
			encontrado = path
			return filepath.SkipAll
		}
		return nil
	})
	return encontrado
}

func rutaSegura(dest, nombre string) (string, error) {
	limpio := filepath.Clean(filepath.FromSlash(nombre))
	if filepath.IsAbs(limpio) || strings.HasPrefix(limpio, "..") {
		return "", fmt.Errorf(tr("entrada de zip insegura: %s", "unsafe zip entry: %s"), nombre)
	}
	return filepath.Join(dest, limpio), nil
}

func extraerZip(zipPath, destino string) error {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return fmt.Errorf(tr("no pude abrir el zip del motor: %w", "could not open the engine zip: %w"), err)
	}
	defer zr.Close()
	for _, zf := range zr.File {
		ruta, err := rutaSegura(destino, zf.Name)
		if err != nil {
			return err
		}
		if zf.FileInfo().IsDir() {
			if err := os.MkdirAll(ruta, 0o755); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(ruta), 0o755); err != nil {
			return err
		}
		rc, err := zf.Open()
		if err != nil {
			return err
		}
		out, err := os.Create(ruta)
		if err != nil {
			rc.Close()
			return err
		}
		_, err = io.Copy(out, rc)
		out.Close()
		rc.Close()
		if err != nil {
			return fmt.Errorf(tr("zip corrupto en %s: %w", "corrupt zip at %s: %w"), zf.Name, err)
		}
	}
	return nil
}

// extraerPaquete elige el extractor según la extensión del paquete.
func extraerPaquete(ruta, destino string) error {
	if strings.HasSuffix(strings.ToLower(ruta), ".tar.gz") {
		return extraerTarGz(ruta, destino)
	}
	return extraerZip(ruta, destino)
}

// extraerTarGz extrae un .tar.gz de llama.cpp (ficheros, directorios y enlaces
// simbólicos relativos que no salgan del destino). Si el disco no admite enlaces
// (exFAT/FAT32), el enlace se sustituye por una copia del fichero al que apunta.
func extraerTarGz(ruta, destino string) error {
	f, err := os.Open(ruta)
	if err != nil {
		return fmt.Errorf(tr("no pude abrir el paquete del motor: %w", "could not open the engine package: %w"), err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return fmt.Errorf(tr("paquete del motor corrupto: %w", "corrupt engine package: %w"), err)
	}
	defer gz.Close()
	type enlace struct{ ruta, objetivo string }
	enlaces := []enlace{}
	tr0 := tar.NewReader(gz)
	for {
		h, err := tr0.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf(tr("paquete del motor corrupto: %w", "corrupt engine package: %w"), err)
		}
		dest, err := rutaSegura(destino, h.Name)
		if err != nil {
			return err
		}
		switch h.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(dest, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
				return err
			}
			out, err := os.OpenFile(dest, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, os.FileMode(h.Mode&0o777)|0o600)
			if err != nil {
				return err
			}
			_, err = io.Copy(out, tr0)
			out.Close()
			if err != nil {
				return fmt.Errorf(tr("paquete corrupto en %s: %w", "corrupt package at %s: %w"), h.Name, err)
			}
		case tar.TypeSymlink:
			objetivo := filepath.Join(filepath.Dir(dest), filepath.FromSlash(h.Linkname))
			if filepath.IsAbs(h.Linkname) || !strings.HasPrefix(objetivo, filepath.Clean(destino)+string(os.PathSeparator)) {
				return fmt.Errorf(tr("enlace inseguro en el paquete: %s -> %s", "unsafe link in the package: %s -> %s"), h.Name, h.Linkname)
			}
			enlaces = append(enlaces, enlace{dest, objetivo})
		}
	}
	// Enlaces simbólicos reales; si el sistema de archivos no los admite (exFAT/FAT32),
	// se sustituyen por copias. Un enlace puede apuntar a otro enlace (libx.so -> libx.so.1
	// -> libx.so.1.2): se resuelven en rondas hasta que no quede ninguno pendiente.
	pendientes := enlaces
	for len(pendientes) > 0 {
		var sinResolver []enlace
		var ultimoErr error
		for _, e := range pendientes {
			if err := os.MkdirAll(filepath.Dir(e.ruta), 0o755); err != nil {
				return err
			}
			os.Remove(e.ruta)
			rel, _ := filepath.Rel(filepath.Dir(e.ruta), e.objetivo)
			if err := os.Symlink(rel, e.ruta); err == nil {
				continue
			}
			datos, err := os.ReadFile(e.objetivo)
			if err != nil {
				sinResolver = append(sinResolver, e)
				ultimoErr = fmt.Errorf(tr("no pude crear el enlace %s: %w", "could not create link %s: %w"), e.ruta, err)
				continue
			}
			if err := os.WriteFile(e.ruta, datos, 0o755); err != nil {
				return err
			}
		}
		if len(sinResolver) == len(pendientes) {
			return ultimoErr // ninguna ronda avanzó: el destino no existe
		}
		pendientes = sinResolver
	}
	return nil
}

func instalarEngine(cfg Config, st *State, variant string) (string, string, error) {
	dir := motorDir(variant)
	exe := encontrarServer(dir)
	if exe != "" && motorInstaladoOK(st, variant) {
		return exe, variant, nil
	}

	// Recuperación del intento anterior: el motor podía quedar en stage_ sin subir a dir.
	if exe == "" {
		if recuperado, err := promoverStage(variant, dir); err == nil {
			relativo, _ := filepath.Rel(baseDir, recuperado)
			registrarMotor(st, variant, st.EngineVersion, relativo)
			if err := guardarEstado(st); err != nil {
				return "", variant, err
			}
			logLinea("INFO", tr("Motor recuperado de ", "Engine recovered from ")+stageDir(variant)+tr(" (sin nueva descarga)", " (no new download)"))
			return recuperado, variant, nil
		}
	}

	// Migración sin descargas: la primera versión guardaba el motor en data\engine.
	if variant == "cpu" && exe == "" {
		if legacy := encontrarServer(engineDir); legacy != "" {
			os.MkdirAll(enginesRoot, 0o755)
			destino := motorDir("cpu")
			if _, err := os.Stat(destino); errors.Is(err, os.ErrNotExist) {
				if err := os.Rename(engineDir, destino); err == nil {
					exe = encontrarServer(destino)
					st.CPUEngineOK = true
					st.EngineOK = true
					if exe != "" {
						if rel, err := filepath.Rel(baseDir, exe); err == nil {
							st.EnginePath = rel
						}
					}
					guardarEstado(st)
					logLinea("INFO", tr("Motor CPU reutilizado de data\\engine (sin nueva descarga)", "CPU engine reused from data\\engine (no new download)"))
					return exe, variant, nil
				} else {
					logLinea("AVISO", tr("No pude migrar data\\engine: ", "Could not migrate data\\engine: ")+err.Error())
				}
			}
		}
	}

	logLinea("INFO", tr("Instalando el motor de IA (", "Installing the AI engine (")+variant+")...")
	releases, err := obtenerReleases(cfg)
	if err != nil {
		return "", variant, err
	}
	necesarios := 1
	if variant == "cuda12" {
		necesarios = 2
	}
	var elegida Release
	var assets []Asset
	for _, rel := range releases {
		candidatos := elegirAssets(rel, cfg, variant)
		if len(candidatos) == necesarios {
			elegida, assets = rel, candidatos
			break
		}
	}
	if len(assets) != necesarios {
		return "", variant, fmt.Errorf(tr("no encontré el paquete completo de llama.cpp para %s en %s x64", "could not find the complete llama.cpp package for %s on %s x64"), variant, runtime.GOOS)
	}
	nombres := []string{}
	for _, a := range assets {
		nombres = append(nombres, a.Name)
	}
	logLinea("INFO", tr("Paquetes: ", "Packages: ")+strings.Join(nombres, " + "))
	stage := stageDir(variant)
	os.RemoveAll(stage)
	if err := os.MkdirAll(stage, 0o755); err != nil {
		return "", variant, err
	}
	for _, asset := range assets {
		zipPath := filepath.Join(downloadsDir, asset.Name)
		if err := descargar(asset.BrowserDownloadURL, zipPath, "Motor", ""); err != nil {
			return "", variant, err
		}
		if err := extraerPaquete(zipPath, stage); err != nil {
			return "", variant, err
		}
		os.Remove(zipPath)
	}
	finalExe, err := promoverStage(variant, dir)
	if err != nil {
		return "", variant, err
	}
	relativo, _ := filepath.Rel(baseDir, finalExe)
	registrarMotor(st, variant, elegida.TagName, relativo)
	if err := guardarEstado(st); err != nil {
		return "", variant, err
	}
	logLinea("INFO", tr("Motor instalado: ", "Engine installed: ")+elegida.TagName+" ("+variant+")")
	return finalExe, variant, nil
}

func instalarModelo(cfg Config, st *State) (string, error) {
	modelo := filepath.Join(modelsDir, cfg.ModelFile)
	esperado := hashEsperadoModelo(cfg, st)
	// Se reutiliza si el estado lo dio por bueno o si hay hash fijado con el que
	// comprobarlo (p. ej. un modelo del catálogo copiado a mano o elegido antes).
	if _, err := os.Stat(modelo); err == nil && ((st.ModelOK && archivoDelEstado(st) == cfg.ModelFile) || esperado != "") {
		if huellaVigente(st, cfg.ModelFile, esperado, modelo) {
			return modelo, nil
		}
		logLinea("INFO", tr("Comprobando la integridad del modelo...", "Checking the model integrity..."))
		real, err := sha256Archivo(modelo)
		if err != nil {
			return "", err
		}
		if esperado == "" || real == esperado {
			if err := anotarHuella(st, cfg.ModelFile, real, modelo); err != nil {
				return "", err
			}
			return modelo, nil
		}
		logLinea("AVISO", tr("El hash del modelo no coincide; se descarga de nuevo", "The model hash does not match; downloading it again"))
		os.Remove(modelo)
	}
	logLinea("INFO", tr("Descargando el modelo de IA (puede tardar un rato)...", "Downloading the AI model (this may take a while)..."))
	logLinea("INFO", "Modelo="+cfg.ModelFile+" URL="+cfg.ModelURL)
	gpuModelo := detectarNVIDIA()
	if gpuModelo.Disponible {
		logLinea("INFO", "GPU="+gpuModelo.Nombre+" driver="+gpuModelo.Driver)
	} else {
		logLinea("INFO", "GPU="+gpuModelo.Razon)
	}
	if err := descargar(cfg.ModelURL, modelo, "Modelo", ""); err != nil {
		return "", err
	}
	real, err := sha256Archivo(modelo)
	if err != nil {
		return "", err
	}
	if esperado != "" && real != esperado {
		os.Remove(modelo)
		return "", errors.New("el modelo descargado está corrupto (SHA256 incorrecto)")
	}
	if esperado == "" {
		logLinea("AVISO", tr("SHA256 no configurado; se registra el calculado: ", "SHA256 not configured; recording the computed one: ")+real)
	}
	if err := anotarHuella(st, cfg.ModelFile, real, modelo); err != nil {
		return "", err
	}
	return modelo, nil
}

// huellaVigente: el modelo ya se verificó con este mismo hash y su tamaño y fecha no
// han cambiado. Si la fecha varía (otra zona horaria en FAT32, copia nueva...) solo
// se pierde el atajo: se vuelve a calcular el hash entero.
func huellaVigente(st *State, archivo, esperado, ruta string) bool {
	h, ok := huellaDe(st, archivo)
	if !ok || h.Tam <= 0 {
		return false
	}
	if esperado != "" && h.SHA256 != esperado {
		return false
	}
	info, err := os.Stat(ruta)
	return err == nil && info.Size() == h.Tam && info.ModTime().UnixNano() == h.Mtime
}

// huellaDe: la huella guardada para ese archivo; si no hay, la del formato antiguo
// (un solo modelo en los campos model_ok/model_sha256/modelo_*).
func huellaDe(st *State, archivo string) (huellaModelo, bool) {
	if h, ok := st.Verificados[archivo]; ok {
		return h, true
	}
	if st.ModelOK && archivoDelEstado(st) == archivo {
		return huellaModelo{SHA256: st.ModelSHA256, Tam: st.ModeloTam, Mtime: st.ModeloMtime}, true
	}
	return huellaModelo{}, false
}

// registrarHuella anota tamaño, fecha y hash de un modelo recién verificado (sin guardar).
func registrarHuella(st *State, archivo, sha, ruta string) error {
	info, err := os.Stat(ruta)
	if err != nil {
		return err
	}
	if st.Verificados == nil {
		st.Verificados = map[string]huellaModelo{}
	}
	st.Verificados[archivo] = huellaModelo{SHA256: sha, Tam: info.Size(), Mtime: info.ModTime().UnixNano()}
	return nil
}

// anotarHuella: registra la huella, marca el modelo como el que está en uso y guarda.
func anotarHuella(st *State, archivo, sha, ruta string) error {
	if err := registrarHuella(st, archivo, sha, ruta); err != nil {
		return err
	}
	h := st.Verificados[archivo]
	st.ModelOK, st.ModelSHA256, st.ModeloArchivo, st.ModeloTam, st.ModeloMtime = true, sha, archivo, h.Tam, h.Mtime
	return guardarEstado(st)
}

// hashEsperadoModelo: el de la config (el catálogo lo fija) o, en modelos propios sin
// hash, el registrado al bajar ese mismo archivo. Vacío = se acepta y se registra.
func hashEsperadoModelo(cfg Config, st *State) string {
	if h := strings.ToLower(strings.TrimSpace(cfg.ModelSHA256)); h != "" {
		return h
	}
	if h, ok := huellaDe(st, cfg.ModelFile); ok {
		return strings.ToLower(strings.TrimSpace(h.SHA256))
	}
	return ""
}

func archivoDelEstado(st *State) string {
	if st.ModeloArchivo == "" {
		return "modelo.gguf"
	}
	return st.ModeloArchivo
}

func comprobarEntorno(cfg Config, modelo string) error {
	if err := asegurarDirs(); err != nil {
		return err
	}
	if _, err := os.Stat(modelo); err == nil {
		return nil
	}
	libre, err := espacioLibre(baseDir)
	if err != nil {
		logLinea("AVISO", tr("No pude medir el espacio libre: ", "Could not measure free space: ")+err.Error())
	} else if float64(libre)/1e9 < cfg.ModelMinGB {
		return fmt.Errorf(tr("poco espacio libre: %.1f GB. Se necesitan %.1f GB", "not enough free space: %.1f GB. %.1f GB are needed"), float64(libre)/1e9, cfg.ModelMinGB)
	}
	if fs := strings.ToUpper(sistemaArchivos(baseDir)); fs == "FAT32" || fs == "FAT" || fs == "VFAT" {
		logLinea("AVISO", tr("Recomendación: formatear la USB en exFAT (FAT32 limita archivos a 4 GB)", "Tip: format the USB drive as exFAT (FAT32 limits files to 4 GB)"))
	}
	return nil
}

func puertoLibre(host string, inicial int) (int, error) {
	for p := inicial; p < inicial+50; p++ {
		ln, err := net.Listen("tcp", fmt.Sprintf("%s:%d", host, p))
		if err == nil {
			ln.Close()
			return p, nil
		}
	}
	return 0, fmt.Errorf(tr("no encuentro un puerto libre entre %d y %d", "no free port found between %d and %d"), inicial, inicial+49)
}

func generarClaveAPI() (string, error) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return "bs-" + hex.EncodeToString(b), nil
}

// ipsLAN: direcciones IPv4 privadas de las interfaces activas (para decir a qué URL conectarse).
func ipsLAN() []string {
	var ips []string
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil
	}
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil && n.IP.IsPrivate() {
			ips = append(ips, n.IP.String())
		}
	}
	return ips
}

// lecturaEnCurso: lectura de stdin que quedó pendiente tras una pregunta con cuenta atrás; la
// reutiliza esperarEnterOSenal para que ese Enter no se pierda en una lectura abandonada.
var lecturaEnCurso chan string

// redSesion: red elegida para esta sesión (local | lan); vacía hasta decidirla.
var redSesion string

// preguntarRed pregunta si se comparte la API en la red local, con cuenta atrás. Sin terminal,
// sin respuesta o con cualquier cosa distinta de s/y: "local". Solo vale para esta sesión.
func preguntarRed(espera time.Duration) string {
	if os.Getenv("BRAINSTICK_NO_PAUSE") != "" || !esTerminal(os.Stdin) {
		return "local"
	}
	if lecturaEnCurso == nil {
		ch := make(chan string, 1)
		lecturaEnCurso = ch
		go func() {
			l, _ := entrada.ReadString('\n')
			ch <- l
		}()
	}
	fmt.Println(tr("\n¿Compartir la IA (API) con otros equipos de la red local? Se protege con una clave.",
		"\nShare the AI (API) with other computers on the local network? It is protected by a key."))
	limite := time.Now().Add(espera)
	tic := time.NewTicker(time.Second)
	defer tic.Stop()
	for {
		resto := int(time.Until(limite).Round(time.Second) / time.Second)
		if resto < 0 {
			resto = 0
		}
		fmt.Printf("\r  "+tr("[s] sí, compartir · [Enter/n] solo este equipo — solo local en %2d s ", "[y] yes, share · [Enter/n] this computer only — local-only in %2d s ")+"  ", resto)
		select {
		case l := <-lecturaEnCurso:
			lecturaEnCurso = nil
			fmt.Println()
			r := strings.ToLower(strings.TrimSpace(l))
			if r == "s" || r == "si" || r == "sí" || r == "y" || r == "yes" {
				return "lan"
			}
			return "local"
		case <-tic.C:
			if !time.Now().Before(limite) {
				fmt.Println()
				return "local"
			}
		}
	}
}

// mostrarAccesoLAN imprime por consola (nunca al log) cómo conectar desde otros equipos.
func mostrarAccesoLAN(puerto int, clave string) {
	ips := ipsLAN()
	if len(ips) == 0 {
		ips = []string{"<ip-de-este-equipo>"}
	}
	fmt.Println(tr("\nAPI accesible desde la red local (un solo puerto, todos los protocolos):", "\nAPI reachable from the local network (one port, all protocols):"))
	for _, ip := range ips {
		fmt.Printf("  OpenAI:    http://%s:%d/v1   (Authorization: Bearer <clave>)\n", ip, puerto)
		fmt.Printf("  Anthropic: http://%s:%d      (ANTHROPIC_BASE_URL; x-api-key / ANTHROPIC_AUTH_TOKEN = <clave>)\n", ip, puerto)
	}
	fmt.Println(tr("  Clave: ", "  Key: ") + clave)
	fmt.Println(tr("  (en config.json, campo api_key; si el cortafuegos del equipo bloquea el puerto, ábrelo tú)", "  (in config.json, api_key field; if this machine's firewall blocks the port, open it yourself)"))
}

func colaLog(path string, n int) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return "(sin log)"
	}
	lineas := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(lineas) > n {
		lineas = lineas[len(lineas)-n:]
	}
	return strings.Join(lineas, "\n")
}

// errServidorCerrado: el proceso terminó antes de responder (no es un arranque lento).
var errServidorCerrado = errors.New("el servidor se cerró al arrancar")

func esperarServidor(puerto int, terminado <-chan struct{}, timeout time.Duration, archivoLog string) error {
	cli := &http.Client{Timeout: 2 * time.Second}
	t0 := time.Now()
	avisoCarga := 30 * time.Second
	for time.Since(t0) < timeout {
		select {
		case <-terminado:
			fmt.Println()
			return fmt.Errorf("%w. Cola del log:\n%s", errServidorCerrado, colaLog(archivoLog, 15))
		default:
		}
		resp, err := cli.Get(fmt.Sprintf("http://127.0.0.1:%d/health", puerto))
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
		}
		fmt.Print(tr("\rCargando el modelo en memoria...", "\rLoading the model into memory..."))
		if t := time.Since(t0); t >= avisoCarga {
			avisoCarga += 30 * time.Second
			fmt.Println()
			logLinea("INFO", fmt.Sprintf(tr("Cargando el modelo... %d s (espero hasta %d s)", "Loading the model... %d s (waiting up to %d s)"), int(t.Seconds()), int(timeout.Seconds())))
		}
		time.Sleep(time.Second)
	}
	fmt.Println()
	return fmt.Errorf("el modelo tardó demasiado en cargar (más de %d s). Cola del log:\n%s", int(timeout.Seconds()), colaLog(archivoLog, 15))
}

func abrirNavegador(url string) {
	if runtime.GOOS == "windows" {
		cmd := exec.Command("cmd", "/c", "start", "", url)
		if err := cmd.Start(); err != nil {
			logLinea("AVISO", tr("No pude abrir el navegador: ", "Could not open the browser: ")+err.Error()+tr("  Abre ", "  Open ")+url)
		}
		return
	}
	if exe, err := exec.LookPath("xdg-open"); err == nil {
		if err := exec.Command(exe, url).Start(); err != nil {
			logLinea("AVISO", tr("No pude abrir el navegador: ", "Could not open the browser: ")+err.Error()+tr("  Abre ", "  Open ")+url)
		}
		return
	}
	logLinea("INFO", tr("Abre manualmente ", "Open manually ")+url)
}

func sondear(url string) sondaResultado {
	for _, metodo := range []string{http.MethodHead, http.MethodGet} {
		req, err := http.NewRequest(metodo, url, nil)
		if err != nil {
			return sondaResultado{Metodo: metodo, Error: err.Error()}
		}
		req.Header.Set("User-Agent", userAgent)
		cli := &http.Client{Timeout: 8 * time.Second}
		resp, err := cli.Do(req)
		if err != nil {
			return sondaResultado{Metodo: metodo, Error: fmt.Sprintf("%T: %v", err, err)}
		}
		if resp.StatusCode >= 400 && metodo == http.MethodHead && (resp.StatusCode == 403 || resp.StatusCode == 404 || resp.StatusCode == 405) {
			resp.Body.Close()
			continue
		}
		cuerpo := ""
		if metodo == http.MethodGet {
			b, _ := io.ReadAll(io.LimitReader(resp.Body, 120))
			cuerpo = strings.ReplaceAll(string(b), "\n", " ")
		}
		resultado := sondaResultado{
			Metodo:   metodo,
			HTTP:     resp.StatusCode,
			Tipo:     resp.Header.Get("Content-Type"),
			Longitud: resp.Header.Get("Content-Length"),
			Cuerpo:   cuerpo,
		}
		resp.Body.Close()
		return resultado
	}
	return sondaResultado{Metodo: "-", Error: "sin respuesta"}
}

func motorDir(variant string) string {
	return filepath.Join(enginesRoot, variant)
}

func stageDir(variant string) string {
	return filepath.Join(enginesRoot, "stage_"+variant)
}

func registrarMotor(st *State, variant, version, relativo string) {
	st.EngineOK = true
	st.EngineVersion = version
	st.EnginePath = relativo
	switch variant {
	case "cpu":
		st.CPUEngineOK = true
	case "vulkan":
		st.VulkanEngineOK = true
	default:
		st.CUDAEngineOK = true
	}
}

func promoverStage(variant, dir string) (string, error) {
	stage := stageDir(variant)
	exeStage := encontrarServer(stage)
	if exeStage == "" {
		return "", errors.New("el paquete no contiene " + nombreServer())
	}
	if info, err := os.Stat(exeStage); err != nil || info.Size() == 0 {
		return "", errors.New(nombreServer() + " está vacío o no es legible")
	}
	relDentro, err := filepath.Rel(stage, exeStage)
	if err != nil {
		return "", err
	}
	antiguo := dir + "_old"
	os.RemoveAll(antiguo)
	if _, err := os.Stat(dir); err == nil {
		if err := os.Rename(dir, antiguo); err != nil {
			return "", err
		}
	}
	if err := os.Rename(stage, dir); err != nil {
		return "", err
	}
	os.RemoveAll(antiguo)
	finalExe := filepath.Join(dir, relDentro)
	if _, err := os.Stat(finalExe); err != nil {
		return "", fmt.Errorf(tr("motor instalado pero no encontré %s: %w", "engine installed but %s was not found: %w"), finalExe, err)
	}
	return finalExe, nil
}

type gpuInfo struct {
	Disponible  bool
	Nombre      string
	Driver      string
	Razon       string
	DriverMayor int
	VRAMGB      float64
}

func driverMayor(version string) int {
	n, _ := strconv.Atoi(strings.Split(strings.TrimSpace(version), ".")[0])
	return n
}

// reservaSistemaGB: memoria que se deja libre para el sistema, el navegador y el servidor.
const reservaSistemaGB = 6.0
const contextoMaxAutoDefecto = 131072

// contextoPorPresupuesto: (VRAM + RAM libre − modelo − reserva) / bytes de caché KV por token,
// redondeado hacia abajo a múltiplos de 8192, con tope en el contexto nativo y en maxAuto
// (0 = contextoMaxAutoDefecto). Devuelve 0 si no queda presupuesto.
func contextoPorPresupuesto(m modeloCatalogo, vramGB, ramGB float64, maxAuto int) (int, string) {
	if maxAuto <= 0 {
		maxAuto = contextoMaxAutoDefecto
	}
	presupuesto := vramGB + ramGB - m.TamGB - reservaSistemaGB
	detalle := fmt.Sprintf(tr("presupuesto %.1f GB", "budget %.1f GB"), presupuesto)
	if presupuesto <= 0 {
		return 0, detalle
	}
	n := int(presupuesto * 1e9 / float64(m.KVBytesToken))
	n -= n % 8192
	if m.CtxNativo > 0 && n > m.CtxNativo {
		n = m.CtxNativo
	}
	if n > maxAuto {
		n = maxAuto
		detalle += fmt.Sprintf(tr(" (tope auto %d)", " (auto cap %d)"), maxAuto)
	}
	return n, detalle + fmt.Sprintf(" → %d", n)
}

func contextoEfectivo(cfg Config, gpu gpuInfo) (int, string) {
	if !cfg.ContextoAuto {
		n := cfg.Contexto
		if n < 1024 {
			n = 4096
		}
		return n, tr("ajuste manual en config", "manual setting in config")
	}
	ram := memoriaDisponibleGB()
	vram := gpu.VRAMGB
	razon := fmt.Sprintf(tr("VRAM %.1f GB, RAM libre %.1f GB", "VRAM %.1f GB, free RAM %.1f GB"), vram, ram)
	niveles := [3]int{16384, 8192, 4096}
	if m, ok := buscarModelo(cfg.Modelo); ok && m.Contextos[0] > 0 {
		niveles = m.Contextos
		razon += fmt.Sprintf(tr(", modelo %s", ", model %s"), m.ID)
		if m.KVBytesToken > 0 {
			n, detalle := contextoPorPresupuesto(m, vram, ram, cfg.ContextoMaxAuto)
			if n >= niveles[2] {
				return n, razon + ", " + detalle
			}
			razon += ", " + detalle
		}
	}
	if vram >= 10 || ram >= 16 {
		return niveles[0], razon
	}
	if vram >= 6 || ram >= 8 {
		return niveles[1], razon
	}
	return niveles[2], razon
}

func detectarNVIDIA() gpuInfo {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "nvidia-smi", "--query-gpu=name,driver_version,memory.total", "--format=csv,noheader").Output()
	if err != nil {
		return gpuInfo{Razon: tr("no detectada (sin nvidia-smi o sin driver NVIDIA)", "not detected (no nvidia-smi or no NVIDIA driver)")}
	}
	lineas := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lineas) == 0 || strings.TrimSpace(lineas[0]) == "" {
		return gpuInfo{Razon: tr("nvidia-smi respondió sin datos", "nvidia-smi returned no data")}
	}
	partes := strings.Split(lineas[0], ",")
	info := gpuInfo{Disponible: true, Nombre: strings.TrimSpace(partes[0])}
	if len(partes) > 1 {
		info.Driver = strings.TrimSpace(partes[1])
		info.DriverMayor = driverMayor(info.Driver)
	}
	if len(partes) > 2 {
		mb := primerNumero(partes[2])
		if mb > 0 {
			info.VRAMGB = mb / 1024
		}
	}
	return info
}

func primerNumero(texto string) float64 {
	campos := strings.FieldsFunc(texto, func(r rune) bool {
		return !(r >= '0' && r <= '9' || r == '.')
	})
	if len(campos) == 0 {
		return 0
	}
	n, _ := strconv.ParseFloat(campos[0], 64)
	return n
}

func hayAssetCUDA(releases []Release) bool {
	for _, rel := range releases {
		for _, a := range rel.Assets {
			n := strings.ToLower(a.Name)
			if esPaquete(n) && strings.Contains(n, "cuda") && strings.Contains(n, claveSO()) && strings.Contains(n, "x64") {
				return true
			}
		}
	}
	return false
}

func diag(cfg Config, st *State) int {
	logLinea("INFO", "=== diag: inicio ===")
	logLinea("INFO", fmt.Sprintf("diag version=%s go=%s sistema=%s", version, runtime.Version(), runtime.GOOS))
	logLinea("INFO", "diag BASE="+baseDir)
	logLinea("INFO", fmt.Sprintf("diag config=%s existe=%t", configPath, existe(configPath)))
	logLinea("INFO", fmt.Sprintf("diag state=%s existe=%t", statePath, existe(statePath)))
	logLinea("INFO", "diag log="+logPath)
	logLinea("INFO", "diag credenciales=ninguna (no se usan tokens; no se registran valores)")
	logLinea("INFO", "diag log_fallos="+logFallosPath())
	variantDiag, gpuDiag := variantDeseada(cfg)
	if gpuDiag.Disponible {
		logLinea("INFO", fmt.Sprintf("diag gpu=%s driver=%s", gpuDiag.Nombre, gpuDiag.Driver))
	} else {
		logLinea("INFO", "diag gpu="+gpuDiag.Razon)
	}
	if gpuDiag.Razon != "" {
		logLinea("INFO", "diag gpu_nota="+gpuDiag.Razon)
	}
	logLinea("INFO", fmt.Sprintf("diag modo_gpu=%s variant_elegida=%s min_driver=%d", cfg.ModoGPU, variantDiag, cfg.CUDAMinDriver))
	libre, errEspacio := espacioLibre(baseDir)
	if errEspacio != nil {
		logLinea("INFO", "diag espacio_libre=no medible: "+errEspacio.Error())
	} else {
		logLinea("INFO", fmt.Sprintf("diag espacio_libre=%.2f GB umbral=%.2f GB", float64(libre)/1e9, cfg.ModelMinGB))
	}
	if _, err := aplicarModelo(&cfg); err != nil {
		logLinea("ERROR", "diag "+err.Error())
	}
	libreDiag := 0.0
	if b, err := espacioLibre(baseDir); err == nil {
		libreDiag = float64(b) / 1e9
	}
	recDiag, motivoDiag := recomendarModelo(memoriaTotalGB(), gpuDiag.VRAMGB, libreDiag)
	logLinea("INFO", fmt.Sprintf("diag modelo=%q recomendado=%s (%s) ram_total=%.1f GB", cfg.Modelo, recDiag, motivoDiag, memoriaTotalGB()))
	logLinea("INFO", fmt.Sprintf("diag modelo_url=%s", cfg.ModelURL))
	tokensDiag, razonDiag := contextoEfectivo(cfg, gpuDiag)
	logLinea("INFO", fmt.Sprintf("diag modelo_archivo=%s contexto=%d auto=%t motivo=%s hilos_cpu_detectados=%d", cfg.ModelFile, tokensDiag, cfg.ContextoAuto, razonDiag, runtime.NumCPU()))

	modelo := filepath.Join(modelsDir, cfg.ModelFile)
	tamano := int64(0)
	if info, err := os.Stat(modelo); err == nil {
		tamano = info.Size()
	}
	logLinea("INFO", fmt.Sprintf("diag modelo=%s existe=%t tamano=%d", modelo, existe(modelo), tamano))
	logLinea("INFO", fmt.Sprintf("diag motor_cpu=%s ok=%t", encontrarServer(motorDir("cpu")), st.CPUEngineOK))
	logLinea("INFO", fmt.Sprintf("diag motor_cuda=%s ok=%t", encontrarServer(motorDir("cuda12")), st.CUDAEngineOK))
	if exeVk := encontrarServer(motorDir("vulkan")); exeVk != "" {
		ds, errVk := dispositivosVulkan(exeVk)
		logLinea("INFO", fmt.Sprintf("diag motor_vulkan=%s ok=%t dispositivos=%+v err=%v", exeVk, st.VulkanEngineOK, ds, errVk))
	} else {
		logLinea("INFO", fmt.Sprintf("diag motor_vulkan=(no instalado) ok=%t", st.VulkanEngineOK))
	}
	logLinea("INFO", fmt.Sprintf("diag motor_legacy=%s engine_ok=%t version=%s", encontrarServer(engineDir), st.EngineOK, st.EngineVersion))
	logLinea("INFO", fmt.Sprintf("diag stage_cpu=%s stage_cuda=%s", encontrarServer(stageDir("cpu")), encontrarServer(stageDir("cuda12"))))
	logLinea("INFO", fmt.Sprintf("diag model_ok=%t hash_estado=%s hash_integrado=%s", st.ModelOK, cortar(st.ModelSHA256, 12), cortar(hashModeloConfirmado, 12)))

	api := sondear(urlAPI(cfg))
	logLinea("INFO", fmt.Sprintf("diag API GitHub: %+v", api))
	remoto := sondear(cfg.ModelURL)
	logLinea("INFO", fmt.Sprintf("diag modelo remoto: %+v", remoto))

	okAssets := false
	releases, err := obtenerReleases(cfg)
	if err != nil {
		logLinea("AVISO", fmt.Sprintf("diag release: no verificable (%v)", err))
	} else {
		var elegida Release
		var asset Asset
		for _, rel := range releases {
			if a, ok := elegirAsset(rel, cfg, variantDiag); ok {
				elegida, asset = rel, a
				break
			}
		}
		okAssets = asset.Name != ""
		zips := 0
		muestra := []string{}
		for _, a := range elegida.Assets {
			if esPaquete(a.Name) {
				zips++
				if len(muestra) < 5 {
					muestra = append(muestra, a.Name)
				}
			}
		}
		logLinea("INFO", fmt.Sprintf("diag releases_consultados=%d release=%s zips=%d elegido=%s", len(releases), elegida.TagName, zips, asset.Name))
		logLinea("INFO", fmt.Sprintf("diag cuda_disponible_en_release=%t motor_elegido=%s", hayAssetCUDA(releases), variantDiag))
		logLinea("INFO", fmt.Sprintf("diag zips_muestra=%v", muestra))
	}

	ok := existe(configPath) && existe(logsDir) && api.HTTP == 200 && remoto.HTTP == 200 && okAssets
	resultado := "CON AVISOS"
	codigo := 1
	if ok {
		resultado, codigo = "OK", 0
	}
	logLinea("INFO", fmt.Sprintf("diag resultado=%s exit=%d", resultado, codigo))
	logLinea("INFO", "=== diag: fin ===")
	return codigo
}

func existe(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func cortar(s string, n int) string {
	if s == "" {
		return "sin hash"
	}
	if len(s) > n {
		return s[:n]
	}
	return s
}

func selftest() int {
	goosAsset = "windows"
	defer func() { goosAsset = runtime.GOOS }()
	logLinea("INFO", "=== selftest: inicio ===")
	temporal := filepath.Join(downloadsDir, "selftest")
	os.RemoveAll(temporal)
	os.MkdirAll(temporal, 0o755)
	defer os.RemoveAll(temporal)
	tipos := []bool{}
	marcar := func(nombre string, ok bool) {
		tipos = append(tipos, ok)
		nivel := "INFO"
		estado := "OK  "
		if !ok {
			nivel, estado = "ERROR", "FAIL"
		}
		logLinea(nivel, "selftest "+estado+" "+nombre)
	}

	cfg, err := cargarConfig()
	marcar("config JSON válido", err == nil && cfg.ModelURL != "")

	configAnt := configPath
	configPath = filepath.Join(temporal, "config_viejo.json")
	os.WriteFile(configPath, []byte(`{"schema":1,"contexto":4096}`), 0o644)
	cfgMig, errMig := cargarConfig()
	marcar("migración de config a contexto auto", errMig == nil && cfgMig.Schema == 5 && cfgMig.ElegirModelo == "inicio" && cfgMig.Modelo == "" && cfgMig.ContextoAuto && cfgMig.Contexto == 8192)
	configPath = configAnt

	p, err := puertoLibre("127.0.0.1", 18080)
	marcar("puerto libre", err == nil && p >= 18080 && p < 18130)

	dato := []byte(strings.Repeat("nemotron", 100))
	archivoHash := filepath.Join(temporal, "hash.tmp")
	os.WriteFile(archivoHash, dato, 0o644)
	h1, e1 := sha256Archivo(archivoHash)
	h2, e2 := sha256Archivo(archivoHash)
	marcar("SHA256 determinista", e1 == nil && e2 == nil && h1 == h2)
	infoH, _ := os.Stat(archivoHash)
	stHu := &State{ModelOK: true, ModelSHA256: h1, ModeloArchivo: "hash.tmp", ModeloTam: infoH.Size(), ModeloMtime: infoH.ModTime().UnixNano()}
	vigente := huellaVigente(stHu, "hash.tmp", h1, archivoHash)
	otroHash := huellaVigente(stHu, "hash.tmp", "otro", archivoHash)
	otroArchivo := huellaVigente(stHu, "modelo.gguf", h1, archivoHash)
	os.Chtimes(archivoHash, infoH.ModTime().Add(time.Hour), infoH.ModTime().Add(time.Hour))
	tocado := huellaVigente(stHu, "hash.tmp", h1, archivoHash)
	archivoHash2 := filepath.Join(temporal, "hash2.tmp")
	os.WriteFile(archivoHash2, []byte("otro"), 0o644)
	stMu := &State{}
	errMu := registrarHuella(stMu, "hash2.tmp", "h2", archivoHash2)
	errMu2 := registrarHuella(stMu, "hash.tmp", h1, archivoHash)
	marcar("huellas de varios modelos a la vez", errMu == nil && errMu2 == nil && huellaVigente(stMu, "hash2.tmp", "h2", archivoHash2) &&
		huellaVigente(stMu, "hash.tmp", h1, archivoHash) && hashEsperadoModelo(Config{ModelFile: "hash.tmp"}, stMu) == h1)
	marcar("huella del modelo evita rehash", vigente && !otroHash && !otroArchivo && !tocado && !huellaVigente(&State{ModelOK: true, ModeloArchivo: "hash.tmp"}, "hash.tmp", "", archivoHash))
	marcar("parser de driver NVIDIA", driverMayor("560.94") == 560 && driverMayor("531.79") == 531)
	marcar("parser de VRAM nvidia-smi", primerNumero("12288 MiB") == 12288)
	ctxManual, razonManual := contextoEfectivo(Config{ContextoAuto: false, Contexto: 7777}, gpuInfo{})
	marcar("contexto manual", ctxManual == 7777 && razonManual != "")
	ctxAuto, razonAuto := contextoEfectivo(configPorDefecto(), gpuInfo{VRAMGB: 12})
	marcar("contexto auto según recursos", ctxAuto >= 4096 && ctxAuto <= 16384 && razonAuto != "")
	cfgGrande := configPorDefecto()
	cfgGrande.Modelo = "grande"
	ctxGrande, _ := contextoEfectivo(cfgGrande, gpuInfo{VRAMGB: 12})
	cfgNormal := configPorDefecto()
	cfgNormal.Modelo = "normal"
	ctxNormal, _ := contextoEfectivo(cfgNormal, gpuInfo{VRAMGB: 12})
	marcar("contexto por modelo (grande >= 16384, normal 16384 o menos)", ctxGrande >= 16384 && ctxNormal <= 16384)
	mg, _ := buscarModelo("grande")
	pTorre, _ := contextoPorPresupuesto(mg, 12, 28, 0)
	pSinTope, _ := contextoPorPresupuesto(mg, 12, 28, 262144)
	pJusto, _ := contextoPorPresupuesto(mg, 0, 28, 0)
	pNada, _ := contextoPorPresupuesto(mg, 0, 20, 0)
	marcar("contexto por presupuesto (torre 131072 con tope, 262144 sin él, justo múltiplo de 8192, sin margen 0)", pTorre == 131072 && pSinTope == 262144 && pJusto > 0 && pJusto%8192 == 0 && pJusto < 131072 && pNada == 0)

	falso := Release{Assets: []Asset{
		{Name: "llama-b1-bin-win-cpu-x64.zip"},
		{Name: "llama-b1-bin-win-cuda-12.4-x64.zip"},
		{Name: "cudart-llama-bin-win-cuda-12.4-x64.zip"},
		{Name: "llama-b1-bin-linux-x64.zip"},
	}}
	a, ok := elegirAsset(falso, cfg, "cpu")
	marcar("selección de asset CPU", ok && strings.HasSuffix(a.Name, "cpu-x64.zip"))
	conVulkan := Release{Assets: append([]Asset{
		{Name: "llama-b1-bin-win-vulkan-arm64.zip"},
		{Name: "llama-b1-bin-win-vulkan-x64.zip"},
	}, falso.Assets...)}
	aVk := elegirAssets(conVulkan, cfg, "vulkan")
	aCPU, _ := elegirAsset(conVulkan, cfg, "cpu")
	marcar("selección de asset Vulkan (x64, no arm64; CPU no coge Vulkan)", len(aVk) == 1 && aVk[0].Name == "llama-b1-bin-win-vulkan-x64.zip" && aCPU.Name == "llama-b1-bin-win-cpu-x64.zip")
	ds := analizarDispositivos("MESA-INTEL: warning: Haswell Vulkan support is incomplete\r\nAvailable devices:\r\n  Vulkan0: Intel(R) HD Graphics 4400 (HSW GT2) (1536 MiB, 1200 MiB free)\r\n  Vulkan1: AMD Radeon RX 6600 (8176 MiB, 8000 MiB free)\r\n")
	marcar("lectura de --list-devices", len(ds) == 2 && ds[0].Nombre == "Intel(R) HD Graphics 4400 (HSW GT2)" && ds[0].LibreMiB == 1200 && ds[1].TotalMiB == 8176 && len(analizarDispositivos("Available devices:\n")) == 0)
	stVk := &State{VulkanEngineOK: true}
	marcar("estado por motor", motorInstaladoOK(stVk, "vulkan") && !motorInstaladoOK(stVk, "cpu") && !motorInstaladoOK(stVk, "cuda12"))
	cfgCPU := cfg
	cfgCPU.ModoGPU = "cpu"
	cCPU, _ := candidatosMotor(cfgCPU, stVk)
	cfgVk := cfg
	cfgVk.ModoGPU = "vulkan"
	cVk, _ := candidatosMotor(cfgVk, stVk)
	marcar("candidatos según modo_gpu", strings.Join(cCPU, ",") == "cpu" && strings.Join(cVk, ",") == "vulkan,cpu")
	cudaAssets := elegirAssets(falso, cfg, "cuda12")
	tieneBin := false
	tieneCudart := false
	for _, a := range cudaAssets {
		if strings.HasPrefix(a.Name, "cudart-") {
			tieneCudart = true
		} else if strings.Contains(a.Name, "cuda-12.4") {
			tieneBin = true
		}
	}
	marcar("selección de assets CUDA (bin + cudart)", len(cudaAssets) == 2 && tieneBin && tieneCudart)

	// Linux: asset ubuntu-x64 (CPU) y ubuntu-vulkan-x64; el CUDA de Linux no se elige.
	goosAsset = "linux"
	relLinux := Release{Assets: []Asset{
		{Name: "llama-b1-bin-ubuntu-vulkan-x64.tar.gz"},
		{Name: "llama-b1-bin-ubuntu-rocm-7.2-x64.tar.gz"},
		{Name: "llama-b1-bin-ubuntu-arm64.tar.gz"},
		{Name: "llama-b1-bin-ubuntu-x64.tar.gz"},
		{Name: "llama-b1-bin-ubuntu-cuda-12.8-x64.tar.gz"},
		{Name: "cudart-llama-b1-bin-ubuntu-cuda-12.8-x64.tar.gz"},
		{Name: "llama-b1-bin-ubuntu-cuda-13.5-x64.tar.gz"},
		{Name: "llama-b1-bin-win-cpu-x64.zip"},
	}}
	aLC, _ := elegirAsset(relLinux, cfg, "cpu")
	aLV, _ := elegirAsset(relLinux, cfg, "vulkan")
	cudaLinux := elegirAssets(relLinux, cfg, "cuda12")
	marcar("Linux: asset CPU ubuntu-x64, Vulkan ubuntu-vulkan-x64, CUDA 12.8 (bin+cudart)", aLC.Name == "llama-b1-bin-ubuntu-x64.tar.gz" && aLV.Name == "llama-b1-bin-ubuntu-vulkan-x64.tar.gz" && len(cudaLinux) == 2 && strings.Contains(cudaLinux[0].Name, "cuda-12.8") && !strings.Contains(cudaLinux[0].Name, "cudart") && strings.Contains(cudaLinux[1].Name, "cudart"))
	var tgz bytes.Buffer
	gzw := gzip.NewWriter(&tgz)
	tw := tar.NewWriter(gzw)
	cuerpo := []byte("servidor-falso")
	tw.WriteHeader(&tar.Header{Name: "llama-b1/", Typeflag: tar.TypeDir, Mode: 0o755})
	tw.WriteHeader(&tar.Header{Name: "llama-b1/llama-server", Typeflag: tar.TypeReg, Mode: 0o755, Size: int64(len(cuerpo))})
	tw.Write(cuerpo)
	tw.WriteHeader(&tar.Header{Name: "llama-b1/libx.so", Typeflag: tar.TypeSymlink, Linkname: "llama-server"})
	tw.Close()
	gzw.Close()
	dirTar, _ := os.MkdirTemp("", "bs-tar")
	defer os.RemoveAll(dirTar)
	rutaTar := filepath.Join(dirTar, "p.tar.gz")
	os.WriteFile(rutaTar, tgz.Bytes(), 0o644)
	errTar := extraerPaquete(rutaTar, filepath.Join(dirTar, "out"))
	exeTar := encontrarServer(filepath.Join(dirTar, "out"))
	infoTar, _ := os.Stat(exeTar)
	enlTar, _ := os.ReadFile(filepath.Join(dirTar, "out", "llama-b1", "libx.so"))
	marcar("Linux: extrae .tar.gz (llama-server ejecutable y enlace simbólico)", errTar == nil && exeTar != "" && infoTar.Mode()&0o100 != 0 && string(enlTar) == string(cuerpo))
	var tgzMalo bytes.Buffer
	gzw2 := gzip.NewWriter(&tgzMalo)
	tw2 := tar.NewWriter(gzw2)
	tw2.WriteHeader(&tar.Header{Name: "a/enlace", Typeflag: tar.TypeSymlink, Linkname: "../../fuera"})
	tw2.Close()
	gzw2.Close()
	os.WriteFile(rutaTar, tgzMalo.Bytes(), 0o644)
	marcar("Linux: rechaza enlaces que salen del destino", extraerPaquete(rutaTar, filepath.Join(dirTar, "out2")) != nil)
	goosAsset = "windows"

	var zipBuf bytes.Buffer
	zw := zip.NewWriter(&zipBuf)
	entrada, _ := zw.Create("llama-server.exe")
	entrada.Write([]byte("servidor-falso"))
	zw.Close()
	zipFalso := append([]byte{}, zipBuf.Bytes()...)
	var srvMotor *httptest.Server
	srvMotor = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/tags/b1") {
			json.NewEncoder(w).Encode(Release{TagName: "b1", Assets: []Asset{{
				Name:               "llama-b1-bin-win-cpu-x64.zip",
				BrowserDownloadURL: srvMotor.URL + "/cpu.zip",
			}}})
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Write(zipFalso)
	}))
	baseAnt, dataAnt := baseDir, dataDir
	engineAnt := engineDir
	enginesAnt, downloadsAnt := enginesRoot, downloadsDir
	logsAnt, stateAnt := logsDir, statePath
	baseDir = filepath.Join(temporal, "base")
	dataDir = filepath.Join(baseDir, "data")
	enginesRoot = filepath.Join(dataDir, "engines")
	engineDir = filepath.Join(dataDir, "engine")
	downloadsDir = filepath.Join(dataDir, "downloads")
	logsDir = filepath.Join(dataDir, "logs")
	statePath = filepath.Join(dataDir, "state.json")
	for _, d := range []string{dataDir, enginesRoot, downloadsDir, logsDir} {
		os.MkdirAll(d, 0o755)
	}
	cfgMotor := cfg
	cfgMotor.LlamaAPI = srvMotor.URL
	cfgMotor.LlamaTag = "b1"
	cfgMotor.AssetKeywords = []string{"cpu"}
	stMotor := &State{}
	rutaMotor, varianteMotor, errMotor := instalarEngine(cfgMotor, stMotor, "cpu")
	leidoMotor, errLecturaMotor := os.ReadFile(rutaMotor)
	marcar("instalación de motor en directorio final", errMotor == nil && varianteMotor == "cpu" && errLecturaMotor == nil && string(leidoMotor) == "servidor-falso" && stMotor.CPUEngineOK)

	// Simula el fallo real: motor descargado en stage_ pero no promovido a su carpeta.
	os.Rename(motorDir("cpu"), stageDir("cpu"))
	srvMotor.Close()
	cfgMotor.LlamaAPI = "http://127.0.0.1:1"
	stRecuperado := &State{}
	rutaRec, varianteRec, errRec := instalarEngine(cfgMotor, stRecuperado, "cpu")
	leidoRec, errLecturaRec := os.ReadFile(rutaRec)
	baseDir, dataDir = baseAnt, dataAnt
	engineDir = engineAnt
	enginesRoot, downloadsDir = enginesAnt, downloadsAnt
	logsDir, statePath = logsAnt, stateAnt
	marcar("recuperación de stage sin descarga", errRec == nil && varianteRec == "cpu" && errLecturaRec == nil && string(leidoRec) == "servidor-falso" && stRecuperado.CPUEngineOK)

	contenido := []byte(strings.Repeat("abcdefghij", 5000))
	servidor := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Write(contenido)
	}))
	dest := filepath.Join(temporal, "descargado.bin")
	parte := filepath.Join(temporal, "descargado.part")
	err = descargar(servidor.URL+"/archivo.bin", dest, "Prueba", parte)
	servidor.Close()
	leido, errLectura := os.ReadFile(dest)
	marcar("descarga local", err == nil && errLectura == nil && string(leido) == string(contenido))

	// Analizador de llama-server con líneas reales de b12843, en trozos que
	// cortan líneas por la mitad, y con un límite de 300 bytes para server.log.
	logReal := strings.Join([]string{
		"0.00.176.187 I srv    load_model: initializing, n_slots = 1, n_ctx_slot = 128, kv_unified = 'false'",
		"0.00.664.553 I slot print_timing: id  0 | task 0 | prompt eval time =      13.87 ms /    32 tokens (    0.43 ms per token,  2306.47 tokens per second)",
		"0.00.664.562 I slot print_timing: id  0 | task 0 |        eval time =     126.85 ms /    60 tokens (    2.15 ms per token,   465.10 tokens per second)",
		"0.00.664.564 I slot print_timing: id  0 | task 0 |       total time =     140.73 ms /    92 tokens",
		"0.00.664.632 I slot      release: id  0 | task 0 | stop processing: n_tokens = 91, truncated = 0",
		"0.00.698.596 E srv    send_error: task id = 61, error: request (588 tokens) exceeds the available context size (128 tokens), try increasing it",
		"0.00.698.603 I slot      release: id  0 | task 61 | stop processing: n_tokens = 91, truncated = 0",
		"0.00.792.867 I slot print_timing: id  0 | task 64 | prompt eval time =       3.61 ms /     4 tokens (    0.90 ms per token,  1108.34 tokens per second)",
		"0.00.792.875 I slot print_timing: id  0 | task 64 |        eval time =      78.40 ms /    40 tokens (    2.01 ms per token,   497.42 tokens per second)",
		"0.00.792.898 I slot      release: id  0 | task 64 | stop processing: n_tokens = 120, truncated = 0",
	}, "\r\n") + "\r\n"
	var avisos []string
	var guardado strings.Builder
	an := nuevoAnalizador(&guardado, 300, 4096, "prueba", "cpu", func(nivel, msg string) { avisos = append(avisos, nivel+" "+msg) })
	for i := 0; i < len(logReal); i += 37 {
		fin := min(i+37, len(logReal))
		an.Write([]byte(logReal[i:fin]))
	}
	est := an.Estadisticas()
	marcar("analizador: 2 respuestas y 100 tokens", est.Peticiones == 2 && est.TokensGenerados == 100 && est.TokensPrompt == 36)
	marcar("analizador: contexto real 128 y 1 error de contexto", est.ContextoReal == 128 && est.ErroresContexto == 1)
	tps := est.TpsGeneracion()
	marcar("analizador: tk/s medio", tps > 487 && tps < 488)
	cuenta := func(sub string) int {
		n := 0
		for _, a := range avisos {
			if strings.Contains(a, sub) {
				n++
			}
		}
		return n
	}
	marcar("analizador: avisos (recorte, respuesta, 90%, límite)", cuenta("128") >= 3 && cuenta("tk/s") == 2 && cuenta("588") == 1 && len(avisos) == 6)
	marcar("analizador: server.log limitado", strings.HasPrefix(guardado.String(), logReal[:300]) && strings.Contains(guardado.String(), "[brainstick] server.log"))
	marcar("resumen de sesión", len(resumenSesion(est, gpuInfo{Razon: "prueba"})) == 4)
	senalPrueba := make(chan os.Signal, 1)
	conEnter := !esperarEnterOSenal(bufio.NewReader(strings.NewReader("\n")), senalPrueba)
	conEOF := esperarEnterOSenal(bufio.NewReader(strings.NewReader("")), senalPrueba)
	lectorParado, _ := io.Pipe()
	senalPrueba <- syscall.SIGTERM
	conSenal := esperarEnterOSenal(bufio.NewReader(lectorParado), senalPrueba)
	marcar("cierre con Enter, ventana cerrada o señal", conEnter && conEOF && conSenal)

	idiomaAnt := idiomaActual
	marcar("idioma: entorno > config > sistema", resolverIdioma("en", "es", "es") == "en" && resolverIdioma("", "en_US", "es") == "en" && resolverIdioma("auto", "auto", "en-GB") == "en")
	marcar("idioma: por defecto español", resolverIdioma("", "auto", "") == "es" && resolverIdioma("fr", "", "de_DE.UTF-8") == "es")
	idiomaActual = "en"
	ingles := tr("hola", "hello")
	idiomaActual = "es"
	marcar("tr() según idioma", ingles == "hello" && tr("hola", "hello") == "hola")
	idiomaActual = idiomaAnt

	// Informe de colaboración (mejora 8).
	dInf := datosInforme{
		Fecha: time.Date(2026, 11, 29, 10, 30, 0, 0, time.UTC), Sistema: "Windows 11 Pro 24H2 (26100)",
		CPU: "Intel(R) Core(TM) i5-4200U CPU @ 1.60GHz", Hilos: 4, RAMGB: 8.2, SistemaFich: "exFAT",
		Version: "0.2.0", LlamaTag: "b12843", Motor: "cpu", Contexto: 4096, RazonContexto: "prueba",
		Modelo: "modelo.gguf", ModeloSHA: hashModeloConfirmado,
		Stats: Estadisticas{Peticiones: 2, TokensGenerados: 100, MsGeneracion: 10000, TokensPrompt: 50, MsPrompt: 1000, SegundosArranque: 3.5},
	}
	infOK := textoInforme(dInf)
	marcar("informe generado pasa la validación", len(validarInforme(infOK)) == 0)
	saneado := sanearInforme("equipo PC-MARTA usuario marta en C:\\Users\\marta\\x e 192.168.7.23", []string{"PC-MARTA", "marta"})
	marcar("saneado quita equipo, usuario, ruta e IP", !strings.Contains(strings.ToLower(saneado), "marta") && !strings.Contains(saneado, "192.168") && !strings.Contains(saneado, "C:\\"))
	conRuta := strings.Replace(infOK, "exFAT", "C:\\Users\\pepe\\usb", 1)
	sinCampo := strings.Replace(infOK, "| Replies |", "| Respuestas |", 1)
	marcar("validación rechaza ruta privada y campo ausente", len(validarInforme(conRuta)) > 0 && len(validarInforme(sinCampo)) > 0 && len(validarInforme("hola")) > 0)
	nomInf := nombreArchivoInforme(dInf)
	marcar("nombre de informe", nomInf == "intel-r-core-tm-i5-4200u-cpu-1-60ghz-cpu-only-20261129-1030.md")
	prCorta, _ := urlsInforme(nomInf, "breve")
	prLarga, issueInf := urlsInforme(nomInf, strings.Repeat("x", maxURLInforme))
	marcar("URLs de colaboración (con y sin contenido)", strings.Contains(prCorta, "&value=breve") && !strings.Contains(prLarga, "&value=") && strings.Contains(issueInf, "template="+plantillaIssue))
	cfgCol := configPorDefecto()
	stCol := &State{Arranques: 1}
	lector := bufio.NewReader(strings.NewReader("x\n"))
	ofrecerColaboracion(lector, &cfgCol, stCol, dInf)
	_, errLect := lector.ReadString('\n')
	marcar("no pregunta en el primer arranque", errLect == nil && cfgCol.RecordarColaboracion)

	// Residentes y plazo de carga.
	marcar("residentes: nombres", esNombreResidente("llama-server.exe") && esNombreResidente("ollama app.exe") && esNombreResidente("ollama") && !esNombreResidente("chrome.exe") && !esNombreResidente("llamativo.exe"))
	marcar("residentes: ruta de esta USB", esDeEstaUSB(filepath.Join(baseDir, "data", "engines", "cuda12", "llama-server.exe"), baseDir) && !esDeEstaUSB(filepath.Join(filepath.Dir(baseDir), "otra", "llama-server.exe"), baseDir) && !esDeEstaUSB("", baseDir))
	csvR, _ := parsearProcesosCSV("\"ProcessId\",\"Name\",\"ExecutablePath\"\n\"123\",\"ollama.exe\",\"C:\\Ollama\\ollama.exe\"\n")
	marcar("residentes: CSV de PowerShell", len(csvR) == 1 && csvR[0].PID == 123 && csvR[0].Ruta == `C:\Ollama\ollama.exe`)
	var cerrados []int
	falsoListar := func() ([]procesoResidente, error) {
		return []procesoResidente{{PID: 1, Nombre: "llama-server", Ruta: filepath.Join(baseDir, "x", "llama-server")}, {PID: 2, Nombre: "ollama", Ruta: "/opt/ollama"}}, nil
	}
	falsoMatar := func(pid int) error { cerrados = append(cerrados, pid); return nil }
	cerrarResiduales("preguntar", bufio.NewReader(strings.NewReader("n\n")), falsoListar, falsoMatar)
	soloPropio := len(cerrados) == 1 && cerrados[0] == 1
	cerrados = nil
	cerrarResiduales("preguntar", bufio.NewReader(strings.NewReader("")), falsoListar, falsoMatar)
	sinRespuesta := len(cerrados) == 1 && cerrados[0] == 1
	cerrados = nil
	cerrarResiduales("preguntar", bufio.NewReader(strings.NewReader("s\n")), falsoListar, falsoMatar)
	conSi := len(cerrados) == 2
	cerrados = nil
	cerrarResiduales("off", bufio.NewReader(strings.NewReader("s\n")), falsoListar, falsoMatar)
	marcar("residentes: propio siempre, ajeno solo con sí, off no toca", soloPropio && sinRespuesta && conSi && len(cerrados) == 0)
	marcar("plazo de carga por tamaño", plazoCarga(180, 0) == 180*time.Second && plazoCarga(180, 20542732576) == 20*time.Minute && plazoCarga(1200, 2<<30) == 1200*time.Second)

	// Autoactualización (mejora 6).
	marcar("versiones: comparación semver", esMasNueva("v0.2.0", "v0.1.9") && esMasNueva("v1.0.0", "v0.9.9") && esMasNueva("v0.10.0", "v0.9.0") && !esMasNueva("v0.1.0", "v0.1.0") && !esMasNueva("v0.1.0", "v0.2.0") && !esMasNueva("v0.2.0", "dev") && !esMasNueva("basura", "v0.1.0"))
	hSum, okSum := hashDeSumas("aaa  otro.txt\n"+hashModeloConfirmado+"  "+assetExe+"\n", assetExe)
	_, okFalta := hashDeSumas("abc  "+assetExe+"x\n", assetExe)
	marcar("SHA256SUMS: hash del exe", okSum && hSum == hashModeloConfirmado && !okFalta)
	marcar("ruta .old", rutaOld(`C:\USB\BrainStick.exe`) == `C:\USB\BrainStick.old.exe` && rutaOld("/x/brainstick") == "/x/brainstick.old")
	cfgUp := configPorDefecto()
	cfgUp.AutoUpdate = "off"
	relOff, _ := comprobarActualizacion(cfgUp, bufio.NewReader(strings.NewReader("")))
	marcar("auto_update=off no consulta", !relOff && configPorDefecto().AutoUpdate == "preguntar")

	// Mejora 4: catálogo de modelos.
	catOK := len(catalogoModelos) == 3
	vistos := map[string]bool{}
	for _, m := range catalogoModelos {
		_, errHex := hex.DecodeString(m.SHA256)
		catOK = catOK && len(m.SHA256) == 64 && errHex == nil && m.MinGB > m.TamGB && !vistos[m.ID] && !vistos[m.Archivo] &&
			strings.HasPrefix(m.URL, "https://huggingface.co/") && strings.HasSuffix(m.URL, ".gguf")
		vistos[m.ID], vistos[m.Archivo] = true, true
	}
	normalCat, _ := buscarModelo("normal")
	marcar("catálogo de modelos coherente", catOK && normalCat.Archivo == "modelo.gguf" && normalCat.SHA256 == hashModeloConfirmado)
	rec := func(ram, vram, disco float64) string { r, _ := recomendarModelo(ram, vram, disco); return r }
	marcar("recomendación por RAM/VRAM/disco", rec(7.7, 0, 50) == "ligero" && rec(16, 0, 50) == "normal" && rec(16, 12, 50) == "normal" && rec(32, 12, 50) == "grande" &&
		rec(16, 16, 50) == "grande" && rec(32, 12, 20) == "normal" && rec(32, 12, 8) == "normal" && rec(16, 0, 5) == "ligero" && rec(8, 8, 50) == "normal" && rec(8, 12, 50) == "normal")
	el1, okEl1 := interpretarEleccion("", "normal")
	el2, okEl2 := interpretarEleccion(" 1 ", "normal")
	el3, okEl3 := interpretarEleccion("Grande", "normal")
	_, okEl4 := interpretarEleccion("4", "normal")
	_, okEl5 := interpretarEleccion("enorme", "normal")
	marcar("elección en el menú", el1 == "normal" && okEl1 && el2 == "ligero" && okEl2 && el3 == "grande" && okEl3 && !okEl4 && !okEl5)
	menu := func(txt string) string { return elegirModelo(bufio.NewReader(strings.NewReader(txt)), "ligero", "x") }
	marcar("menú: respuesta, EOF y basura", menu("2\n") == "normal" && menu("") == "ligero" && menu("zz\nzz\nzz\n") == "ligero" && menu("zz\n3\n") == "grande")
	si := func(ids ...string) map[string]bool {
		r := map[string]bool{}
		for _, id := range ids {
			r[id] = true
		}
		return r
	}
	pl1 := planificarModelo("grande", si("ligero"), si("ligero", "normal", "grande"))
	pl2 := planificarModelo("grande", si("ligero"), si("ligero"))
	pl3 := planificarModelo("normal", si("ligero", "normal"), si())
	pl4 := planificarModelo("ligero", si("grande"), si("ligero"))
	pl5 := planificarModelo("normal", si(), si("ligero", "normal"))
	marcar("plan: usar lo que hay y bajar el recomendado", pl1 == planModelo{"ligero", "grande"} && pl2 == planModelo{"ligero", ""} &&
		pl3 == planModelo{"normal", ""} && pl4 == planModelo{"ligero", ""} && pl5 == planModelo{"normal", ""})
	marcar("recomendado ajustado a la USB", ajustarAUSB("grande", si(), si("ligero", "normal")) == "normal" && ajustarAUSB("grande", si("grande"), si()) == "grande" &&
		ajustarAUSB("normal", si(), si()) == "ligero" && ajustarAUSB("normal", si(), si("ligero", "normal", "grande")) == "normal")
	menuU := func(txt string) (string, bool) {
		return menuModelos(bufio.NewReader(strings.NewReader(txt)), pl1, "grande", "x", si("ligero"))
	}
	mu1, iu1 := menuU("\n")
	mu2, iu2 := menuU("")
	mu3, iu3 := menuU("3\n")
	marcar("menú de cada arranque: Intro, EOF y número", mu1 == "ligero" && iu1 && mu2 == "ligero" && !iu2 && mu3 == "grande" && !iu3)
	cfgM := configPorDefecto()
	cfgM.Modelo = "ligero"
	cambioL, errL := aplicarModelo(&cfgM)
	cfgP := configPorDefecto()
	cfgP.Modelo, cfgP.ModelURL, cfgP.ModelSHA256 = "personalizado", "https://example.org/x.gguf", ""
	cambioP, errP := aplicarModelo(&cfgP)
	cfgX := configPorDefecto()
	cfgX.Modelo = "raro"
	_, errX := aplicarModelo(&cfgX)
	marcar("aplicar modelo a la config", cambioL && errL == nil && cfgM.ModelFile == "modelo-ligero.gguf" && cfgM.ModelMinGB == 2.9 &&
		!cambioP && errP == nil && cfgP.ModelURL == "https://example.org/x.gguf" && errX != nil)
	cfgV := configPorDefecto()
	cfgV2 := configPorDefecto()
	cfgV2.ModelURL = "https://example.org/x.gguf"
	marcar("migración a schema 4", modeloTrasMigrar(cfgV, true) == "normal" && modeloTrasMigrar(cfgV, false) == "" && modeloTrasMigrar(cfgV2, true) == "personalizado")
	stH := &State{ModelOK: true, ModelSHA256: "abc"}
	cfgH := configPorDefecto()
	cfgH.ModelSHA256, cfgH.ModelFile = "", "propio.gguf"
	sinHash := hashEsperadoModelo(cfgH, stH)
	stH.ModeloArchivo = "propio.gguf"
	conHash := hashEsperadoModelo(cfgH, stH)
	marcar("hash esperado por archivo", sinHash == "" && conHash == "abc" && hashEsperadoModelo(cfgM, stH) == cfgM.ModelSHA256 && archivoDelEstado(&State{}) == "modelo.gguf")

	marcar("VC redist: decisión por código y DLL", necesitaVCRedist(0xc0000135, []string{"msvcp140.dll"}) && !necesitaVCRedist(0xc0000135, nil) && !necesitaVCRedist(1, []string{"msvcp140.dll"}))
	dllsT := filepath.Join(temporal, "sys32")
	os.MkdirAll(dllsT, 0o755)
	os.WriteFile(filepath.Join(dllsT, "vcruntime140.dll"), []byte("x"), 0o644)
	marcar("VC redist: DLL ausentes", len(faltanDLLsVC(dllsT)) == 2 && len(faltanDLLsVC(temporal)) == 3)
	okI0, _ := interpretarInstalacionVC(0)
	okI3, _ := interpretarInstalacionVC(3010)
	okI1, _ := interpretarInstalacionVC(1638)
	okIc, _ := interpretarInstalacionVC(1223)
	okIx, _ := interpretarInstalacionVC(5)
	marcar("VC redist: códigos del instalador", okI0 && okI3 && okI1 && !okIc && !okIx)

	correctos := 0
	for _, ok := range tipos {
		if ok {
			correctos++
		}
	}
	codigo := 1
	if correctos == len(tipos) {
		codigo = 0
	}
	logLinea("INFO", fmt.Sprintf("selftest resultado=%d/%d exit=%d", correctos, len(tipos), codigo))
	logLinea("INFO", "=== selftest: fin ===")
	return codigo
}

func ejecutar() int {
	fmt.Printf(tr("=== BrainStick %s · IA local en tu USB (llama.cpp) ===\n", "=== BrainStick %s · local AI on your USB drive (llama.cpp) ===\n"), version)
	cfg, err := cargarConfig()
	if err != nil {
		fallo(err.Error())
	}
	idiomaActual = resolverIdioma(os.Getenv("BRAINSTICK_LANG"), cfg.Idioma, idiomaSistema())
	if relanzado, codigoNuevo := comprobarActualizacion(cfg, entrada); relanzado {
		return codigoNuevo
	}
	cerrarResiduales(cfg.CerrarResidentes, entrada, listarResidentes, cerrarProceso)
	modeloFondo, err := resolverModelo(&cfg, entrada)
	if err != nil {
		fallo(err.Error())
	}
	cancelarFondo := context.CancelFunc(func() {})
	var resultadoFondo <-chan resultadoFondo
	st := &State{}
	if err := leerJSON(statePath, st); err != nil {
		fallo(err.Error())
	}
	st.Arranques++
	if err := guardarEstado(st); err != nil {
		fallo(err.Error())
	}
	modelo := filepath.Join(modelsDir, cfg.ModelFile)
	if err := comprobarEntorno(cfg, modelo); err != nil {
		fallo(err.Error())
	}
	candidatos, nv := candidatosMotor(cfg, st)
	if nv.Disponible {
		logLinea("INFO", fmt.Sprintf(tr("GPU NVIDIA detectada: %s driver %s", "NVIDIA GPU detected: %s driver %s"), nv.Nombre, nv.Driver))
	}
	if nv.Razon != "" {
		logLinea("INFO", "GPU NVIDIA: "+nv.Razon)
	}
	logLinea("INFO", tr("Motores a probar: ", "Engines to try: ")+strings.Join(candidatos, " -> "))
	var (
		cmd            *exec.Cmd
		terminado      chan struct{}
		analizador     *analizadorServidor
		logf           *os.File
		variant        string
		gpuContexto    gpuInfo
		tokensContexto int
		razonContexto  string
		puerto         int
		lan            bool
		inicioArranque time.Time
		errArranque    error
	)
	modeloListo := false
	archivoLog := filepath.Join(logsDir, "server.log")
	for i, v := range candidatos {
		ultimo := i == len(candidatos)-1
		engine, gpu, err := prepararMotor(cfg, st, v, nv)
		if err != nil {
			if ultimo {
				fallo(err.Error())
			}
			logLinea("AVISO", fmt.Sprintf(tr("Motor %s descartado: %s. Pruebo %s.", "Engine %s skipped: %s. Trying %s."), v, err.Error(), candidatos[i+1]))
			continue
		}
		variant, gpuContexto = v, gpu
		logLinea("INFO", tr("Motor en uso: ", "Engine in use: ")+variant)
		if !modeloListo {
			if modelo, err = instalarModelo(cfg, st); err != nil {
				fallo(err.Error())
			}
			modeloListo = true
		}
		if cfg.Red != "" && cfg.Red != "local" && cfg.Red != "lan" && cfg.Red != "preguntar" {
			fallo(fmt.Sprintf(tr("red inválida en config: %q (usa \"local\", \"lan\" o \"preguntar\")", "invalid red in config: %q (use \"local\", \"lan\" or \"preguntar\")"), cfg.Red))
		}
		if redSesion == "" {
			// Se decide una sola vez: este bloque se repite al volver a CPU tras un fallo de Vulkan.
			redSesion = cfg.Red
			if redSesion == "preguntar" {
				redSesion = preguntarRed(10 * time.Second)
			}
		}
		lan = redSesion == "lan"
		hostServidor := "127.0.0.1"
		if lan {
			hostServidor = "0.0.0.0"
			if cfg.APIKey == "" {
				if cfg.APIKey, err = generarClaveAPI(); err != nil {
					fallo(err.Error())
				}
				if err = escribirJSON(configPath, cfg); err != nil {
					fallo(err.Error())
				}
				logLinea("INFO", tr("Clave de API generada y guardada en config.json", "API key generated and saved in config.json"))
			}
		}
		if puerto, err = puertoLibre(hostServidor, cfg.PuertoInicial); err != nil {
			fallo(err.Error())
		}
		if _, err := os.Stat(engine); err != nil {
			logLinea("AVISO", tr("El motor desapareció del disco; reinstalándolo antes de arrancar: ", "The engine is missing from disk; reinstalling it before starting: ")+err.Error())
			if engine, _, err = instalarEngine(cfg, st, variant); err != nil {
				fallo(err.Error())
			}
			logLinea("INFO", tr("Motor reinstalado: ", "Engine reinstalled: ")+variant)
		}
		tokensContexto, razonContexto = contextoEfectivo(cfg, gpuContexto)
		logLinea("INFO", fmt.Sprintf(tr("Contexto: auto=%t tokens=%d (%s); un solo slot", "Context: auto=%t tokens=%d (%s); single slot"), cfg.ContextoAuto, tokensContexto, razonContexto))
		logLinea("INFO", fmt.Sprintf(tr("Arrancando servidor en %s:%d", "Starting server on %s:%d"), hostServidor, puerto))
		if logf, err = abrirServerLog(logsDir); err != nil {
			fallo(err.Error())
		}
		analizador = nuevoAnalizador(logf, maxServerLogBytes, tokensContexto, razonContexto, variant, logLinea)
		inicioArranque = time.Now()
		args := []string{
			"-m", modelo,
			"--host", hostServidor,
			"--port", fmt.Sprint(puerto),
			"-c", fmt.Sprint(tokensContexto),
			"--parallel", "1",
			"--cors-origins", "localhost",
		}
		if cfg.Temperatura != nil {
			if t := *cfg.Temperatura; t < 0 || t > 5 {
				fallo(fmt.Sprintf(tr("temperatura fuera de rango (0-5): %v", "temperature out of range (0-5): %v"), t))
			}
			args = append(args, "--temp", strconv.FormatFloat(*cfg.Temperatura, 'f', -1, 64))
			logLinea("INFO", fmt.Sprintf(tr("Temperatura fijada en config: %v", "Temperature set in config: %v"), *cfg.Temperatura))
		}
		ui := map[string]any{}
		if cfg.PromptBase != "" {
			ui["systemMessage"] = cfg.PromptBase
		}
		if len(ui) > 0 {
			uiJSON, err := json.Marshal(ui)
			if err != nil {
				fallo(err.Error())
			}
			args = append(args, "--webui-config", string(uiJSON))
		}
		cmd = exec.Command(engine, args...)
		if lan {
			// Por entorno y no por --api-key: la clave no queda visible en la lista de procesos.
			cmd.Env = append(os.Environ(), "LLAMA_API_KEY="+cfg.APIKey)
		}
		cmd.Stdout = analizador
		cmd.Stderr = analizador
		ocultarVentana(cmd)
		if err := cmd.Start(); err != nil {
			logf.Close()
			fallo(err.Error())
		}
		terminado = make(chan struct{})
		var errSalida error
		go func(c *exec.Cmd, hecho chan struct{}) { errSalida = c.Wait(); close(hecho) }(cmd, terminado)
		var tamModelo int64
		if fi, err := os.Stat(modelo); err == nil {
			tamModelo = fi.Size()
		}
		errArranque = esperarServidor(puerto, terminado, plazoCarga(cfg.EsperaServidorS, tamModelo), archivoLog)
		if errors.Is(errArranque, errServidorCerrado) {
			errArranque = fmt.Errorf("%w (%s: %#x)", errArranque, tr("código de salida", "exit code"), codigoSalida(errSalida))
		}
		if errArranque == nil || ultimo || !errors.Is(errArranque, errServidorCerrado) {
			break
		}
		// El motor GPU no llegó a arrancar (driver o GPU no soportados): siguiente candidato.
		registrarFallo(errArranque.Error())
		logLinea("AVISO", fmt.Sprintf(tr("El motor %s no arrancó en este equipo (detalle en %s); vuelvo a intentarlo con %s.", "Engine %s did not start on this machine (details in %s); retrying with %s."), variant, logFallosPath(), candidatos[i+1]))
		logf.Close()
	}
	codigo := 0
	// Cerrar la ventana con la X (CTRL_CLOSE_EVENT, que Go entrega como SIGTERM) o
	// Ctrl+C: se hace el mismo cierre ordenado que con Enter, sin preguntas. Windows
	// da unos 5 s antes de matar el proceso.
	cierreForzado := false
	senales := make(chan os.Signal, 1)
	signal.Notify(senales, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(senales)
	if errArranque != nil {
		logLinea("ERROR", errArranque.Error())
		registrarFallo(errArranque.Error())
		codigo = 1
	} else {
		analizador.mu.Lock()
		analizador.stats.SegundosArranque = time.Since(inicioArranque).Seconds()
		analizador.mu.Unlock()
		url := fmt.Sprintf("http://127.0.0.1:%d", puerto)
		logLinea("INFO", tr("Listo. Abriendo ", "Ready. Opening ")+url)
		limpiarOld()
		if modeloFondo != "" {
			var ctxFondo context.Context
			ctxFondo, cancelarFondo = context.WithCancel(context.Background())
			resultadoFondo = descargarEnFondo(ctxFondo, modeloFondo)
		}
		if lan {
			mostrarAccesoLAN(puerto, cfg.APIKey)
		}
		abrirNavegador(url)
		fmt.Println(tr("\nDeja esta ventana abierta mientras usas la IA.", "\nKeep this window open while you use the AI."))
		fmt.Println(tr("Pulsa Enter para detener el servidor y poder quitar la USB.", "Press Enter to stop the server so you can remove the USB drive."))
		if os.Getenv("BRAINSTICK_NO_PAUSE") == "" && esTerminal(os.Stdin) {
			cierreForzado = esperarEnterOSenal(entrada, senales)
		} else {
			// Sin terminal (sin Enter posible): se sirve hasta recibir una señal de cierre.
			select {
			case <-terminado:
			case <-senales:
				cierreForzado = true
			}
		}
		if cierreForzado {
			logLinea("INFO", tr("Ventana cerrada: cierre rápido (la próxima vez pulsa Enter para cerrar con todas las opciones).",
				"Window closed: quick shutdown (next time press Enter to close with all options)."))
		}
	}
	select {
	case <-terminado:
	default:
		cmd.Process.Kill()
		<-terminado
	}
	logf.Close()
	resumen := func() {
		for _, l := range resumenSesion(analizador.Estadisticas(), gpuContexto) {
			logLinea("INFO", l)
		}
	}
	if cierreForzado {
		// Primero lo rápido: si la descarga de fondo está comprobando el hash, Windows
		// puede matar el proceso antes de que acabe (el modelo se comprobará al elegirlo).
		resumen()
		cerrarDescargaFondo(cancelarFondo, resultadoFondo, st)
	} else {
		cerrarDescargaFondo(cancelarFondo, resultadoFondo, st)
		resumen()
	}
	if codigo == 0 && os.Getenv("BRAINSTICK_NO_PAUSE") == "" && !cierreForzado {
		sha := st.ModelSHA256
		if sha == "" {
			sha = hashModeloConfirmado
		}
		est := analizador.Estadisticas()
		ofrecerColaboracion(entrada, &cfg, st, datosInforme{
			Fecha: time.Now(), Sistema: versionSistema(), CPU: nombreCPU(), Hilos: runtime.NumCPU(),
			RAMGB: memoriaTotalGB(), GPU: gpuContexto, SistemaFich: sistemaArchivos(baseDir),
			Version: version, LlamaTag: cfg.LlamaTag, Motor: variant, Contexto: est.ContextoReal,
			RazonContexto: razonContexto, Modelo: cfg.ModelFile, ModeloSHA: sha, Stats: est,
		})
	}
	logLinea("INFO", tr("Servidor detenido. Ya puedes quitar la USB.", "Server stopped. You can now remove the USB drive."))
	return codigo
}

// esperarEnterOSenal espera a que se pulse Enter o se cierre la ventana. Devuelve true
// si el cierre fue forzado (señal, o la entrada se cerró sin Enter).
func esperarEnterOSenal(entrada *bufio.Reader, senales <-chan os.Signal) bool {
	linea := make(chan error, 1)
	if lecturaEnCurso != nil {
		// Una pregunta anterior dejó una lectura pendiente: se espera esa, no otra que compita.
		pendiente := lecturaEnCurso
		lecturaEnCurso = nil
		go func() { <-pendiente; linea <- nil }()
	} else {
		go func() {
			_, err := entrada.ReadString('\n')
			linea <- err
		}()
	}
	select {
	case err := <-linea:
		return err != nil
	case <-senales:
		return true
	}
}

func main() {
	if len(os.Args) > 1 && (os.Args[1] == "--version" || os.Args[1] == "version") {
		fmt.Println(version)
		return
	}
	if len(os.Args) > 2 && os.Args[1] == "validar-informes" {
		os.Exit(validarInformes(os.Args[2]))
	}
	if len(os.Args) == 1 && os.Getenv("BRAINSTICK_EN_TERMINAL") == "" && os.Getenv("BRAINSTICK_NO_PAUSE") == "" && !esTerminal(os.Stdin) && relanzarEnTerminal() {
		return
	}
	if err := inicializar(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	if err := asegurarDirs(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	args := os.Args[1:]
	if len(args) > 0 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Println(tr("Uso: BrainStick.exe [diag|selftest|version|validar-informes <carpeta>]", "Usage: BrainStick.exe [diag|selftest|version|validar-informes <folder>]"))
		return
	}
	if len(args) > 0 && args[0] == "diag" {
		cfg, err := cargarConfig()
		if err != nil {
			fallo(err.Error())
		}
		st := &State{}
		if err := leerJSON(statePath, st); err != nil {
			fallo(err.Error())
		}
		os.Exit(diag(cfg, st))
	}
	if len(args) > 0 && args[0] == "selftest" {
		os.Exit(selftest())
	}
	if len(args) > 0 {
		fmt.Fprintln(os.Stderr, tr("Argumento no reconocido: ", "Unknown argument: ")+args[0]+tr(". Usa --help.", ". Use --help."))
		os.Exit(2)
	}
	os.Exit(ejecutar())
}
