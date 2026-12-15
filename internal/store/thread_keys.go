package store

// Keep the root and replies as separate index seeks, as in ByThread.
// Sort keys alone, never the signed records and their bodies. The two
// consumers need different tie breaks: reading order vs. posting order.
const threadKeys = `SELECT id, author, agent, created, epoch, seq FROM records ` + whereByThread + `
 UNION ALL SELECT id, author, agent, created, epoch, seq FROM records ` + whereThreadRoot
const threadReadOrder = ` ORDER BY created, author, seq, id`
const threadStart = `SELECT id FROM (` + threadKeys + `)` + threadReadOrder
const threadAfter = `SELECT id FROM (` + threadKeys + `) WHERE (created, author, seq, id) > (?, ?, ?, ?)` + threadReadOrder
const threadWriters = `SELECT author, agent FROM (` + threadKeys + `) ORDER BY created DESC, author, epoch, seq`

// WalkThreadIDs visits messages in reading order, strictly after p (zero
// starts at the beginning). The caller may stop before decoding the rest.
func (rd *Reader) WalkThreadIDs(room, root string, p Place, visit func(string) (bool, error)) error {
	q := threadStart
	args := []any{room, root, room, root, root}
	if p.ID != "" {
		q = threadAfter
		args = append(args, ms(p.Created), p.Author, p.Seq, p.ID)
	}
	rows, err := rd.tx.Query(q, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return err
		}
		if more, err := visit(id); err != nil || !more {
			return err
		}
	}
	return rows.Err()
}

// ThreadWriters visits each post's writer, newest first, breaking ties
// by stream position as a stable time sort of ByThread would.
func (rd *Reader) ThreadWriters(room, root string, visit func(author, agent string)) error {
	rows, err := rd.tx.Query(threadWriters, room, root, room, root, root)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var author, agent string
		if err := rows.Scan(&author, &agent); err != nil {
			return err
		}
		visit(author, agent)
	}
	return rows.Err()
}
