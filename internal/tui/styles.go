package tui

import "github.com/charmbracelet/lipgloss"

// Paleta do apiscope (ANSI 256, segura para qualquer terminal).
var (
	colorPrimary = lipgloss.Color("81")  // azul claro
	colorAccent  = lipgloss.Color("205") // rosa
	colorOK      = lipgloss.Color("78")  // verde
	colorWarn    = lipgloss.Color("214") // laranja
	colorErr     = lipgloss.Color("203") // vermelho
	colorDim     = lipgloss.Color("243") // cinza
)

var (
	titleStyle = lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("0")).
			Background(colorAccent).
			Padding(0, 1)

	tabStyle = lipgloss.NewStyle().
			Foreground(colorDim).
			Padding(0, 2)

	activeTabStyle = lipgloss.NewStyle().
			Bold(true).
			Foreground(colorPrimary).
			Padding(0, 2).
			Underline(true)

	panelStyle = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(colorDim).
			Padding(0, 1)

	formLabelStyle = lipgloss.NewStyle().Foreground(colorPrimary).Bold(true)

	statusStyle = lipgloss.NewStyle().
			Foreground(lipgloss.Color("0")).
			Padding(0, 1)

	helpStyle = lipgloss.NewStyle().Foreground(colorDim)

	errStyle = lipgloss.NewStyle().Foreground(colorErr).Bold(true)

	// Estilos do destaque de sintaxe JSON.
	jsonKeyStyle   = lipgloss.NewStyle().Foreground(colorPrimary)
	jsonStrStyle   = lipgloss.NewStyle().Foreground(colorOK)
	jsonNumStyle   = lipgloss.NewStyle().Foreground(colorWarn)
	jsonBoolStyle  = lipgloss.NewStyle().Foreground(colorAccent).Italic(true)
	jsonNullStyle  = lipgloss.NewStyle().Foreground(colorAccent)
	truncNoticeSty = lipgloss.NewStyle().Foreground(colorWarn).Bold(true)
)

// statusStyleFor devolve o estilo da barra de status conforme a semântica.
func statusStyleFor(kind string) lipgloss.Style {
	switch kind {
	case "ok":
		return statusStyle.Background(colorOK)
	case "warn":
		return statusStyle.Background(colorWarn)
	case "err":
		return statusStyle.Background(colorErr)
	default:
		return statusStyle.Background(colorDim)
	}
}

// statusColorForCode colore o código HTTP: 2xx verde, 4xx laranja, 5xx vermelho.
func statusColorForCode(code int) lipgloss.Style {
	switch {
	case code >= 200 && code < 300:
		return lipgloss.NewStyle().Foreground(colorOK).Bold(true)
	case code >= 400 && code < 500:
		return lipgloss.NewStyle().Foreground(colorWarn).Bold(true)
	case code >= 500:
		return lipgloss.NewStyle().Foreground(colorErr).Bold(true)
	case code == 0:
		return lipgloss.NewStyle().Foreground(colorErr).Bold(true)
	default:
		return lipgloss.NewStyle().Foreground(colorDim)
	}
}
