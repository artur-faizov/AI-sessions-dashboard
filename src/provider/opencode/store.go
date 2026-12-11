package opencode

import (
	"database/sql"
	"strconv"
	"strings"
)

// store reads one opencode database in either of its layouts, or both at
// once:
//   - v1 (opencode 1.x): tables session, message, part; a message's role is
//     in its data JSON and all of its content is in part rows.
//   - v2 (opencode 2.x): tables session_v2, session_message, session_part; a
//     message's kind is the type column, a user message carries its text,
//     files and skills in its own data, and an assistant message keeps its
//     text, reasoning and tool parts in session_part rows (or inline in its
//     data "content" when opencode's part_rows setting is off).
//
// Messages and parts come back in the v1 JSON shape, so the readers need
// not care which layout the database has.
type store struct {
	pool *sql.DB
	v1   bool
	v2   bool
	// rows collects parsed rows of the session being recomputed, falling back
	// to the previous computation's cache; nil outside a cached recompute.
	rows *rowCache
	// vers holds batch fingerprints for the whole build; nil makes
	// sessionFactsCached fall back to per-session fingerprint queries.
	vers map[string]sessVer
}

// msg is one message of a session, its data in the v1 shape (nil when the
// JSON does not parse).
type msg struct {
	id      string
	sid     string
	created int64
	v2      bool
	d       map[string]any
}

func (m msg) role() any {
	if m.d == nil {
		return nil
	}
	return m.d["role"]
}

// part is one part of a message, its data in the v1 shape, with the role of
// its message.
type part struct {
	mid  string
	role any
	d    map[string]any
}

// sessRow is one session row; v1 and v2 name these columns the same.
type sessRow struct {
	id, dir                                   string
	parent, title, agent, model               sql.NullString
	in, out, reason, cr, cw, created, updated int64
}

// scanRows closes rows and collects one value per row via scan; a query error
// is returned as is.
func scanRows[T any](rows *sql.Rows, err error, scan func(*sql.Rows) (T, error)) ([]T, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []T
	for rows.Next() {
		v, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// tableNames lists which of the session tables the database has.
func tableNames(pool *sql.DB) (v1, v2 bool, err error) {
	rows, err := pool.Query(`SELECT name FROM sqlite_master WHERE type='table' AND name IN ('session', 'session_v2')`)
	names, err := scanRows(rows, err,
		func(rows *sql.Rows) (name string, err error) { return name, rows.Scan(&name) })
	if err != nil {
		return false, false, err
	}
	for _, name := range names {
		v1 = v1 || name == "session"
		v2 = v2 || name == "session_v2"
	}
	return v1, v2, nil
}

// openStore tells which layouts the database behind pool has; both are
// read when both are present.
func openStore(pool *sql.DB) (*store, error) {
	v1, v2, err := tableNames(pool)
	if err != nil {
		return nil, err
	}
	return &store{pool: pool, v1: v1, v2: v2}, nil
}

// sessV2 reports whether sid lives in the v2 layout. With both layouts
// present a session missing from session_v2 falls back to v1.
func (s *store) sessV2(sid string) (bool, error) {
	if !s.v1 || !s.v2 {
		return s.v2, nil
	}
	var in2 int
	if err := s.pool.QueryRow(`SELECT EXISTS (SELECT 1 FROM session_v2 WHERE id = ?)`, sid).Scan(&in2); err != nil {
		return false, err
	}
	return in2 == 1, nil
}

// sessions lists the sessions that are not archived and have a directory,
// from every layout the database has.
func (s *store) sessions() ([]sessRow, error) {
	var out []sessRow
	for _, t := range s.sessionTables() {
		rows, err := s.pool.Query(
			`SELECT id, parent_id, title, agent, model, directory,
			         tokens_input, tokens_output, tokens_reasoning,
			         tokens_cache_read, tokens_cache_write,
			         time_created, time_updated
			 FROM ` + t + ` WHERE time_archived IS NULL AND directory != ''`)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var r sessRow
			if err := rows.Scan(&r.id, &r.parent, &r.title, &r.agent, &r.model, &r.dir,
				&r.in, &r.out, &r.reason, &r.cr, &r.cw, &r.created, &r.updated); err != nil {
				rows.Close()
				return nil, err
			}
			out = append(out, r)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// sessionDir returns the folder a session ran in, "" when unknown.
func (s *store) sessionDir(sid string) (string, error) {
	for _, t := range s.sessionTables() {
		var dir string
		err := s.pool.QueryRow(`SELECT directory FROM `+t+` WHERE id = ?`, sid).Scan(&dir)
		if err == nil {
			return dir, nil
		}
		if err != sql.ErrNoRows {
			return "", err
		}
	}
	return "", nil
}

func (s *store) sessionTables() []string {
	var out []string
	if s.v1 {
		out = append(out, "session")
	}
	if s.v2 {
		out = append(out, "session_v2")
	}
	return out
}

// messages lists a session's messages created at sinceMs or later, oldest first.
// With a row cache set, rows whose time_updated is unchanged keep their parsed
// JSON; only new or changed rows are parsed.
func (s *store) messages(sid string, sinceMs int64) ([]msg, error) {
	v2, err := s.sessV2(sid)
	if err != nil {
		return nil, err
	}
	q := `SELECT id, time_created, time_updated, '', data FROM message
		 WHERE session_id = ? AND time_created >= ? ORDER BY time_created, id`
	if v2 {
		q = `SELECT id, time_created, time_updated, type, data FROM session_message
		 WHERE session_id = ? AND time_created >= ? ORDER BY seq, id`
	}
	rows, err := s.pool.Query(q, sid, sinceMs)
	return scanRows(rows, err, func(rows *sql.Rows) (msg, error) {
		var m msg
		var updated int64
		var typ, data string
		if err := rows.Scan(&m.id, &m.created, &updated, &typ, &data); err != nil {
			return msg{}, err
		}
		if cm, ok := s.rows.msg(m.id, updated); ok {
			return cm, nil
		}
		m.sid, m.v2, m.d = sid, v2, msgData(v2, typ, data)
		s.rows.putMsg(m.id, updated, m)
		return m, nil
	})
}

// message returns one message by id; ok is false when there is none.
func (s *store) message(mid string) (m msg, ok bool, err error) {
	if s.v2 {
		m, ok, err = s.messageQuery(true, `SELECT id, session_id, time_created, type, data FROM session_message WHERE id = ?`, mid)
		if err != nil || ok {
			return m, ok, err
		}
	}
	if s.v1 {
		return s.messageQuery(false, `SELECT id, session_id, time_created, '', data FROM message WHERE id = ?`, mid)
	}
	return m, false, nil
}

func (s *store) messageQuery(v2 bool, q, mid string) (m msg, ok bool, err error) {
	var typ, data string
	err = s.pool.QueryRow(q, mid).Scan(&m.id, &m.sid, &m.created, &typ, &data)
	if err == sql.ErrNoRows {
		return m, false, nil
	}
	if err != nil {
		return m, false, err
	}
	m.v2, m.d = v2, msgData(v2, typ, data)
	return m, true, nil
}

// parts lists all parts of a session in message order, then part order.
// With a row cache set, unchanged rows keep their parsed JSON.
func (s *store) parts(sid string) ([]part, error) {
	v2, err := s.sessV2(sid)
	if err != nil {
		return nil, err
	}
	if v2 {
		return s.partsV2(sid)
	}
	rows, err := s.pool.Query(
		`SELECT p.id, p.message_id, p.time_updated, COALESCE(m.data, ''), p.data FROM part p
		 LEFT JOIN message m ON m.id = p.message_id
		 WHERE p.session_id = ? ORDER BY m.time_created, m.id, p.id`, sid)
	return scanRows(rows, err, func(rows *sql.Rows) (part, error) {
		var pid, mid, mdata, pdata string
		var updated int64
		if err := rows.Scan(&pid, &mid, &updated, &mdata, &pdata); err != nil {
			return part{}, err
		}
		if cp, ok := s.rows.part(pid, updated); ok {
			return cp, nil
		}
		var role any
		if cm, ok := s.rows.msgAny(mid); ok {
			role = cm.role()
		} else if md := decodeData(mdata); md != nil {
			role = md["role"]
		}
		p := part{mid: mid, role: role, d: decodeData(pdata)}
		s.rows.putPart(pid, updated, p)
		return p, nil
	})
}

// partsOf lists the parts of one message in part order.
func (s *store) partsOf(mid string) ([]map[string]any, error) {
	m, ok, err := s.message(mid)
	if err != nil {
		return nil, err
	}
	if ok && m.v2 {
		rows, err := s.partRowsV2(`message_id = ?`, mid)
		if err != nil {
			return nil, err
		}
		return msgPartsV2(m.d, rows[mid]), nil
	}
	if !s.v1 {
		return nil, nil
	}
	rows, err := s.pool.Query("SELECT data FROM part WHERE message_id = ? ORDER BY id", mid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []map[string]any
	for rows.Next() {
		var data string
		if err := rows.Scan(&data); err != nil {
			return nil, err
		}
		out = append(out, decodeData(data))
	}
	return out, rows.Err()
}

// msgData decodes a message's data JSON into the v1 shape. typ is the v2
// type column ("" for v1, whose role is in the JSON already).
func msgData(v2 bool, typ, data string) map[string]any {
	d := decodeData(data)
	if !v2 || d == nil {
		return d
	}
	switch typ {
	case "assistant":
		d["role"] = "assistant"
		if m := sub(d, "model"); m != nil {
			d["modelID"], _ = m["id"].(string)
			d["providerID"], _ = m["providerID"].(string)
		}
	case "user", "synthetic", "system", "skill", "shell":
		// all of these reach the model as user input; only "user" (and the
		// human's own "!cmd" shell runs) carry human text
		d["role"] = "user"
	default: // idle, compaction, agent-switched, model-switched, ...
		d["role"] = typ
	}
	d["v2type"] = typ
	return d
}

// partRowsV2 reads session_part rows matching where, grouped by message id,
// each group in ordinal order and in the v1 shape. With a row cache set,
// unchanged rows keep their parsed JSON.
func (s *store) partRowsV2(where string, arg string) (map[string][]map[string]any, error) {
	rows, err := s.pool.Query(`SELECT message_id, ordinal, time_updated, data FROM session_part WHERE `+where+` ORDER BY message_id, ordinal`, arg)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]map[string]any{}
	for rows.Next() {
		var mid, data string
		var ordinal int
		var updated int64
		if err := rows.Scan(&mid, &ordinal, &updated, &data); err != nil {
			return nil, err
		}
		key := mid + "|" + strconv.Itoa(ordinal)
		if cp, ok := s.rows.part(key, updated); ok {
			out[mid] = append(out[mid], cp.d)
			continue
		}
		d := partV2(decodeData(data))
		s.rows.putPart(key, updated, part{mid: mid, d: d})
		out[mid] = append(out[mid], d)
	}
	return out, rows.Err()
}

func (s *store) partsV2(sid string) ([]part, error) {
	msgs, err := s.messages(sid, 0)
	if err != nil {
		return nil, err
	}
	rows, err := s.partRowsV2(`session_id = ?`, sid)
	if err != nil {
		return nil, err
	}
	var out []part
	for _, m := range msgs {
		for _, d := range msgPartsV2(m.d, rows[m.id]) {
			out = append(out, part{mid: m.id, role: m.role(), d: d})
		}
	}
	return out, nil
}

// msgPartsV2 returns the parts of a v2 message (data already in the v1
// shape): the session_part rows of an assistant message, else its inline
// content; parts built from the data of the user input messages.
func msgPartsV2(d map[string]any, rows []map[string]any) []map[string]any {
	if d == nil {
		return rows
	}
	if d["role"] == "assistant" {
		if len(rows) > 0 {
			return rows
		}
		var out []map[string]any
		if items, ok := d["content"].([]any); ok {
			for _, it := range items {
				if p, ok := it.(map[string]any); ok {
					out = append(out, partV2(p))
				}
			}
		}
		return out
	}
	text, _ := d["text"].(string)
	var out []map[string]any
	switch d["v2type"] {
	case "user":
		if strings.TrimSpace(text) != "" {
			out = append(out, map[string]any{"type": "text", "text": text})
		}
		for _, f := range objs(d["files"]) {
			name, _ := f["name"].(string)
			out = append(out, map[string]any{"type": "file", "mime": f["mime"], "filename": name})
		}
		for _, sk := range objs(d["skills"]) {
			if t, _ := sk["text"].(string); strings.TrimSpace(t) != "" {
				out = append(out, map[string]any{"type": "text", "text": t, "synthetic": true, "skill": sk["name"]})
			}
		}
	case "skill":
		if strings.TrimSpace(text) != "" {
			out = append(out, map[string]any{"type": "text", "text": text, "synthetic": true, "skill": d["name"]})
		}
	case "synthetic", "system":
		if strings.TrimSpace(text) != "" {
			out = append(out, map[string]any{"type": "text", "text": text, "synthetic": true})
		}
	case "shell":
		if cmd, _ := d["command"].(string); strings.TrimSpace(cmd) != "" {
			out = append(out, map[string]any{"type": "text", "text": "!" + cmd})
		}
	}
	return out
}

func objs(v any) []map[string]any {
	arr, _ := v.([]any)
	var out []map[string]any
	for _, x := range arr {
		if m, ok := x.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

// partV2 turns a v2 assistant part into the v1 shape. Text and reasoning
// parts are the same; a tool part's name becomes "tool", its run times
// (time.ran or time.created to time.completed) move into state.time
// {start,end}, its content blocks join into state.output, and the
// "streaming" status (input still arriving) becomes "pending".
func partV2(d map[string]any) map[string]any {
	if d == nil || d["type"] != "tool" {
		return d
	}
	st, tm := sub(d, "state"), sub(d, "time")
	status := st["status"]
	if status == "streaming" {
		status = "pending"
	}
	start := num(tm["ran"])
	if start <= 0 {
		start = num(tm["created"])
	}
	state := map[string]any{
		"status":   status,
		"input":    st["input"],
		"metadata": st["metadata"],
		"time":     map[string]any{"start": start, "end": num(tm["completed"])},
	}
	if out := contentText(st["content"]); out != "" {
		state["output"] = out
	} else if e := sub(st, "error"); e != nil && e["message"] != nil {
		state["output"] = e["message"]
	}
	if e, ok := st["error"]; ok {
		state["error"] = e
	}
	return map[string]any{"type": "tool", "tool": d["name"], "callID": d["id"], "state": state}
}

// contentText joins the text blocks of a v2 tool result.
func contentText(v any) string {
	var b strings.Builder
	for _, c := range objs(v) {
		if t, ok := c["text"].(string); ok && c["type"] == "text" {
			if b.Len() > 0 && !strings.HasSuffix(b.String(), "\n") {
				b.WriteByte('\n')
			}
			b.WriteString(t)
		}
	}
	return b.String()
}
