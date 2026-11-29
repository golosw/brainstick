package main

import "strings"

// Idioma de los mensajes de consola: "es" o "en".
// Prioridad: BRAINSTICK_LANG > "idioma" en config.json > idioma del sistema > español.
var idiomaActual = "es"

func normalizarIdioma(v string) string {
	v = strings.ToLower(strings.TrimSpace(v))
	switch {
	case strings.HasPrefix(v, "es"):
		return "es"
	case strings.HasPrefix(v, "en"):
		return "en"
	}
	return ""
}

func resolverIdioma(entorno, config, sistema string) string {
	for _, v := range []string{entorno, config, sistema} {
		if n := normalizarIdioma(v); n != "" {
			return n
		}
	}
	return "es"
}

// tr elige la cadena según el idioma actual.
func tr(es, en string) string {
	if idiomaActual == "en" {
		return en
	}
	return es
}

func limpiarNombreCPU(s string) string {
	return strings.Join(strings.Fields(s), " ")
}
