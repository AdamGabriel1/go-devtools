package main

// Saida é uma linha que deve ser mostrada, com metadados.
type Saida struct {
	Numero int
	Nivel  string
	Texto  string
	Casou  bool // false quando é só contexto
}

// Janela aplica o filtro com linhas de contexto antes e depois de cada casamento.
type Janela struct {
	f             *Filtro
	inverter      bool
	antes         int
	depois        int
	buffer        []Saida // últimas `antes` linhas não emitidas
	restante      int     // linhas de contexto posterior ainda a emitir
	ultimoEmitido int
}

func NovaJanela(f *Filtro, inverter bool, contexto int) *Janela {
	return &Janela{f: f, inverter: inverter, antes: contexto, depois: contexto}
}

// Empurrar processa a linha n e devolve o que deve ser exibido, em ordem.
func (j *Janela) Empurrar(n int, linha string) []Saida {
	casou := j.f.Aceita(linha)
	if j.inverter {
		casou = !casou
	}
	s := Saida{Numero: n, Nivel: Nivel(linha), Texto: linha, Casou: casou}
	var out []Saida
	if casou {
		// Emite o contexto anterior que ainda não foi mostrado.
		for _, b := range j.buffer {
			if b.Numero > j.ultimoEmitido {
				out = append(out, b)
			}
		}
		j.buffer = j.buffer[:0]
		out = append(out, s)
		j.ultimoEmitido = n
		j.restante = j.depois
		return out
	}
	if j.restante > 0 {
		j.restante--
		s.Casou = false
		j.ultimoEmitido = n
		return append(out, s)
	}
	if j.antes > 0 {
		j.buffer = append(j.buffer, s)
		if len(j.buffer) > j.antes {
			j.buffer = j.buffer[1:]
		}
	}
	return out
}
