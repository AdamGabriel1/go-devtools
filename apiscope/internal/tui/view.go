package tui

import (
	"fmt"
	"sort"
	"strings"

	"github.com/charmbracelet/lipgloss"
)

// tabs é a ordem e os rótulos das abas.
var tabs = []struct {
	name string
	tab  Tab
}{
	{"Response", TabResponse},
	{"Headers", TabHeaders},
	{"History", TabHistory},
	{"Collections", TabCollections},
}

// View renderiza toda a interface do dashboard.
func (m Model) View() string {
	if m.width == 0 {
		return "apiscope — inicializando..."
	}

	var b strings.Builder
	b.WriteString(m.viewHeader())
	b.WriteString("\n")

	if m.mode == ModeForm {
		b.WriteString(m.viewForm())
	} else {
		b.WriteString(m.viewRequestLine())
	}
	b.WriteString("\n")

	switch m.mode {
	case ModeSearch:
		b.WriteString(" Busca " + m.searchInput.View() + "\n")
	case ModeSaveColl:
		b.WriteString(" Favoritar " + m.collInput.View() + "\n")
	}

	b.WriteString(m.viewTabContent())
	b.WriteString("\n")
	b.WriteString(m.viewStatusBar())
	b.WriteString("\n")
	b.WriteString(m.viewHelp())
	return b.String()
}

// viewHeader renderiza o título e as abas.
func (m Model) viewHeader() string {
	var parts []string
	parts = append(parts, titleStyle.Render("apiscope"))
	for _, t := range tabs {
		if m.tab == t.tab {
			parts = append(parts, activeTabStyle.Render(t.name))
		} else {
			parts = append(parts, tabStyle.Render(fmt.Sprintf("%d %s", int(t.tab)+1, t.name)))
		}
	}
	if m.loading {
		parts = append(parts, " "+m.spinner.View()+" executando...")
	}
	return " " + strings.Join(parts, " ")
}

// viewRequestLine mostra o estado corrente da requisição quando fora do formulário.
func (m Model) viewRequestLine() string {
	method := Methods[m.methodIdx]
	url := m.urlInput.Value()
	if url == "" {
		url = "(sem URL — ctrl+n para editar)"
	}
	return " " + formLabelStyle.Render(method) + " " + helpStyle.Render(shorten(url, m.width-14))
}

// viewForm renderiza o formulário completo de requisição.
func (m Model) viewForm() string {
	var b strings.Builder

	methodLine := fmt.Sprintf("[ %s ]  (ctrl+o troca método)", Methods[m.methodIdx])
	b.WriteString(" " + formLabelStyle.Render(methodLine) + "\n")

	b.WriteString(" " + formLabelStyle.Render(focusMark(0 == m.formFocus)+" URL") + "\n")
	b.WriteString(" " + m.urlInput.View() + "\n")

	b.WriteString(" " + formLabelStyle.Render(focusMark(1 == m.formFocus)+" Headers (Chave: valor por linha)") + "\n")
	b.WriteString(borderField(m.headerTA.View(), 1 == m.formFocus) + "\n")

	b.WriteString(" " + formLabelStyle.Render(focusMark(2 == m.formFocus)+" Body (JSON)") + "\n")
	b.WriteString(borderField(m.bodyTA.View(), 2 == m.formFocus) + "\n")

	b.WriteString(" " + helpStyle.Render("tab/shift+tab alterna campos · ctrl+e executa · ctrl+o método · esc sai"))
	return b.String()
}

func focusMark(active bool) string {
	if active {
		return "▸"
	}
	return " "
}

// borderField cerca o campo ativo para deixá-lo visível.
func borderField(s string, active bool) string {
	st := panelStyle
	if active {
		st = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(colorPrimary).
			Padding(0, 1)
	}
	return st.Render(s)
}

// viewTabContent devolve o conteúdo da aba ativa.
func (m Model) viewTabContent() string {
	body := panelStyle.Render
	switch m.tab {
	case TabResponse:
		return body(m.clip(m.vp.View()))
	case TabHeaders:
		return body(m.clip(m.headersView()))
	case TabHistory:
		return body(m.histTable.View())
	case TabCollections:
		return body(m.collTable.View())
	default:
		return ""
	}
}

// clip corta o conteúdo para caber na largura da janela.
func (m Model) clip(s string) string {
	if m.width <= 4 {
		return s
	}
	max := m.width - 4
	var out []string
	for i, ln := range strings.Split(s, "\n") {
		if i > m.vp.Height {
			break
		}
		r := []rune(ln)
		if len(r) > max {
			ln = string(r[:max])
		}
		out = append(out, ln)
	}
	return strings.Join(out, "\n")
}

// headersView formata os headers recebidos e metadados da resposta.
func (m Model) headersView() string {
	if m.result == nil {
		return "Nenhuma resposta ainda — execute uma requisição (ctrl+n, depois ctrl+e)."
	}
	res := m.result
	var b strings.Builder
	b.WriteString(fmt.Sprintf("Status   : %d %s\n", res.StatusCode, res.Status))
	b.WriteString(fmt.Sprintf("Tempo    : %d ms\n", res.DurationMS))
	b.WriteString(fmt.Sprintf("Tamanho  : %d bytes%s\n", res.SizeBytes, truncMark(res.Truncated)))
	b.WriteString(fmt.Sprintf("URL      : %s\n", res.URL))
	b.WriteString("Headers recebidos:\n")
	if len(res.Headers) == 0 {
		b.WriteString("  (nenhum)\n")
	}
	keys := make([]string, 0, len(res.Headers))
	for k := range res.Headers {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		b.WriteString(fmt.Sprintf("  %s: %s\n", k, strings.Join(res.Headers[k], ", ")))
	}
	return b.String()
}

func truncMark(t bool) string {
	if t {
		return " (truncado em 20 MB)"
	}
	return ""
}

// viewStatusBar renderiza a barra de status colorida conforme a semântica.
func (m Model) viewStatusBar() string {
	msg := m.status
	if msg == "" {
		msg = "pronto"
	}
	kind := m.statusKind
	if m.loading {
		kind = "warn"
	}
	st := statusStyleFor(kind)
	pad := m.width - lipgloss.Width(st.Render(msg)) - 2
	if pad < 0 {
		pad = 0
	}
	return " " + st.Render(msg) + strings.Repeat(" ", pad)
}

// viewHelp renderiza a linha de atalhos globais.
func (m Model) viewHelp() string {
	return " " + helpStyle.Render("tab abas · ctrl+n nova req · ctrl+e executa · ctrl+f favoritar (History) · ctrl+r/enter reexecutar (Collections) · ctrl+s buscar · q sair")
}
