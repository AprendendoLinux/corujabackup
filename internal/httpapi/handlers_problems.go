package httpapi

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/AprendendoLinux/corujabackup/internal/diagnose"
	"github.com/AprendendoLinux/corujabackup/internal/store"
	"github.com/AprendendoLinux/corujabackup/internal/version"
)

// listProblems: GET /api/problems?status=open|resolved|all&limit=N (0.0.61)
func (s *Server) listProblems(w http.ResponseWriter, r *http.Request, _ *ctxUser) {
	q := r.URL.Query()
	status := q.Get("status")
	switch status {
	case "open", "resolved":
	case "", "all":
		status = ""
	default:
		writeErr(w, 400, "status inválido")
		return
	}
	limit, _ := strconv.Atoi(q.Get("limit"))
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	list, open, err := s.Store.ListProblems(r.Context(), status, limit)
	if err != nil {
		writeErr(w, 500, "erro interno")
		return
	}
	for i := range list {
		if list[i].Status == "open" {
			list[i].Hint = diagnose.Hint(list[i].LastErr)
		}
	}
	writeJSON(w, 200, map[string]any{"problems": list, "open": open})
}

// noteProblem: PATCH /api/problems/{id} {note, resolve} — nota da equipe e, opcionalmente, resolver à mão
func (s *Server) noteProblem(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, 400, "id inválido")
		return
	}
	var in struct {
		Note    string `json:"note"`
		Resolve bool   `json:"resolve"`
	}
	if !decode(w, r, &in) {
		return
	}
	in.Note = strings.TrimSpace(in.Note)
	if utf8.RuneCountInString(in.Note) > 4000 {
		writeErr(w, 400, "a nota pode ter até 4000 caracteres")
		return
	}
	if in.Resolve && in.Note == "" {
		writeErr(w, 400, "para marcar como resolvido, conte na nota o que foi feito")
		return
	}
	who := cu.User.DisplayName
	if who == "" {
		who = cu.User.Username
	}
	if err := s.Store.SetProblemNote(r.Context(), id, in.Note, who, in.Resolve, version.Version); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, 404, "problema não encontrado")
			return
		}
		writeErr(w, 500, "erro interno")
		return
	}
	action := "problem.note"
	if in.Resolve {
		action = "problem.resolve"
	}
	s.Store.Audit(r.Context(), cu.User.ID, cu.User.Username, action, "problema "+strconv.FormatInt(id, 10), s.clientIP(r))
	p, err := s.Store.GetProblem(r.Context(), id)
	if err != nil {
		writeErr(w, 500, "erro interno")
		return
	}
	writeJSON(w, 200, p)
}
