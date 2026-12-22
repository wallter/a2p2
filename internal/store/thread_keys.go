package store

const threadKeys = `SELECT id, author, agent, created, epoch, seq FROM records ` + whereByThread + `
 UNION ALL SELECT id, author, agent, created, epoch, seq FROM records ` + whereThreadRoot
const threadReadOrder = ` ORDER BY created, author, seq, id`
const threadStart = `SELECT id FROM (` + threadKeys + `)` + threadReadOrder
const threadAfter = `SELECT id FROM (` + threadKeys + `) WHERE (created, author, seq, id) > (?, ?, ?, ?)` + threadReadOrder
const threadOthers = `SELECT id FROM (` + threadKeys + `) WHERE (created, author, seq, id) > (?, ?, ?, ?) AND NOT (author = ? AND agent = ?)` + threadReadOrder
const threadWriters = `SELECT author, agent FROM (` + threadKeys + `) ORDER BY created DESC, author, epoch, seq`

func (rd *Reader) WalkThreadIDs(room, root string, p Place, visit func(string) (bool, error)) error {
	q := threadStart
	args := []any{room, root, room, root, root}
	if p.ID != "" {
		q = threadAfter
		args = append(args, ms(p.Created), p.Author, p.Seq, p.ID)
	}
	return rd.walkIDs(q, args, visit)
}

// WalkOthersThreadIDs visits the messages of a thread after p, or all with a
// zero p, that this agent did not write. It leaves them out in SQL, so an
// agent's own replies cost a watch no record reads.
func (rd *Reader) WalkOthersThreadIDs(room, root string, p Place, author, agent string, visit func(string) (bool, error)) error {
	return rd.walkIDs(threadOthers, []any{room, root, room, root, root,
		ms(p.Created), p.Author, p.Seq, p.ID, author, agent}, visit)
}

const branchKeys = `WITH RECURSIVE branch(key) AS (
 VALUES (?)
 UNION
 SELECT records.id FROM branch CROSS JOIN records
 WHERE room = ? AND parent = branch.key AND +kind = 'message'
 AND (+effect = ? OR (parent = ? AND +effect = ?))
 AND (author = ? OR NOT EXISTS (SELECT 1 FROM room_members WHERE room = ?) OR EXISTS (
  SELECT 1 FROM room_members m
  WHERE m.room = records.room AND m.node = records.author AND m.admitted = 1))
)
SELECT records.id FROM branch CROSS JOIN records
WHERE records.room = ? AND records.id = branch.key`

const branchStart = branchKeys + threadReadOrder
const branchAfter = branchKeys + ` AND (created,author,seq,id) >= (?,?,?,?)` + threadReadOrder

func (rd *Reader) WalkBranchIDs(room, under, self string, missing bool, p Place, visit func(string) (bool, error)) error {
	unresolved := ""
	if missing {
		unresolved = under
	}
	q := branchStart
	args := []any{under, room, EffectOK, unresolved, EffectUnresolved, self, room, room}
	if p.ID != "" {
		q = branchAfter
		args = append(args, ms(p.Created), p.Author, p.Seq, p.ID)
	}
	return rd.walkIDs(q, args, visit)
}

func (rd *Reader) walkIDs(q string, args []any, visit func(string) (bool, error)) error {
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
