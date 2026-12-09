package opencode

import (
	"database/sql"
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

// tableNames lists which of the session tables the database has.
func tableNames(pool *sql.DB) (v1, v2 bool, err error) {
	rows, err := pool.Query(`SELECT name FROM sqlite_master WHERE type='table' AND name IN ('session', 'session_v2')`)
	if err != nil {
		return false, false, err
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return false, false, err
		}
		v1 = v1 || name == "session"
		v2 = v2 || name == "session_v2"
	}
	return v1, v2, rows.Err()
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

// eachAssistant calls fn with every assistant message of the sessions that
// sessions lists.
func (s *store) eachAssistant(fn func(sid string, d map[string]any)) error {
	if s.v1 {
		err := s.eachAssistantQuery(false, `SELECT m.session_id, '', m.data FROM message m
			 JOIN session s ON s.id = m.session_id
			 WHERE s.time_archived IS NULL AND s.directory != ''
			   AND m.data LIKE '%"role":"assistant"%'`, fn)
		if err != nil {
			return err
		}
	}
	if s.v2 {
		err := s.eachAssistantQuery(true, `SELECT m.session_id, m.type, m.data FROM session_message m
			 JOIN session_v2 s ON s.id = m.session_id
			 WHERE s.time_archived IS NULL AND s.directory != '' AND m.type = 'assistant'`, fn)
		if err != nil {
			return err
		}
	}
	return nil
}

func (s *store) eachAssistantQuery(v2 bool, q string, fn func(sid string, d map[string]any)) error {
	rows, err := s.pool.Query(q)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var sid, typ, data string
		if err := rows.Scan(&sid, &typ, &data); err != nil {
			return err
		}
		if d := msgData(v2, typ, data); d != nil && d["role"] == "assistant" {
			fn(sid, d)
		}
	}
	return rows.Err()
}

// messages lists a session's messages created at sinceMs or later, oldest first.
func (s *store) messages(sid string, sinceMs int64) ([]msg, error) {
	v2, err := s.sessV2(sid)
	if err != nil {
		return nil, err
	}
	q := `SELECT id, time_created, '', data FROM message
		 WHERE session_id = ? AND time_created >= ? ORDER BY time_created, id`
	if v2 {
		q = `SELECT id, time_created, type, data FROM session_message
		 WHERE session_id = ? AND time_created >= ? ORDER BY seq, id`
	}
	rows, err := s.pool.Query(q, sid, sinceMs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []msg
	for rows.Next() {
		var m msg
		var typ, data string
		if err := rows.Scan(&m.id, &m.created, &typ, &data); err != nil {
			return nil, err
		}
		m.sid, m.v2, m.d = sid, v2, msgData(v2, typ, data)
		out = append(out, m)
	}
	return out, rows.Err()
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
func (s *store) parts(sid string) ([]part, error) {
	v2, err := s.sessV2(sid)
	if err != nil {
		return nil, err
	}
	if v2 {
		return s.partsV2(sid)
	}
	rows, err := s.pool.Query(
		`SELECT p.message_id, COALESCE(m.data, ''), p.data FROM part p
		 LEFT JOIN message m ON m.id = p.message_id
		 WHERE p.session_id = ? ORDER BY m.time_created, m.id, p.id`, sid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []part
	for rows.Next() {
		var mid, mdata, pdata string
		if err := rows.Scan(&mid, &mdata, &pdata); err != nil {
			return nil, err
		}
		var role any
		if md := decodeData(mdata); md != nil {
			role = md["role"]
		}
		out = append(out, part{mid: mid, role: role, d: decodeData(pdata)})
	}
	return out, rows.Err()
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
// each group in ordinal order and in the v1 shape.
func (s *store) partRowsV2(where string, arg string) (map[string][]map[string]any, error) {
	rows, err := s.pool.Query(`SELECT message_id, data FROM session_part WHERE `+where+` ORDER BY message_id, ordinal`, arg)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]map[string]any{}
	for rows.Next() {
		var mid, data string
		if err := rows.Scan(&mid, &data); err != nil {
			return nil, err
		}
		out[mid] = append(out[mid], partV2(decodeData(data)))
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
