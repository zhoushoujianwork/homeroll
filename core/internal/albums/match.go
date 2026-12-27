package albums

import (
	"context"
	"database/sql"
	"encoding/binary"
	"math"
)

const (
	imageDim = 768
	faceDim  = 128

	// Conservative SFace heuristics for grouping suggestions, not identity
	// verification. Keep uncertain matches separate, including similar siblings.
	minSimilarity = 0.62
	minLead       = 0.08
	lookAlikes    = 0.65
)

func unit(v []float32, dim int) bool {
	if len(v) != dim {
		return false
	}
	var norm2 float64
	for _, x := range v {
		norm2 += float64(x) * float64(x)
	}
	return math.Abs(norm2-1) < 1e-4 // also rejects NaN and infinity
}

func pack(v []float32) []byte {
	b := make([]byte, 4*len(v))
	for i, x := range v {
		binary.LittleEndian.PutUint32(b[4*i:], math.Float32bits(x))
	}
	return b
}

func unpack(v []float32, b []byte) error {
	if len(b) != 4*len(v) {
		return errInvalid
	}
	for i := range v {
		v[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[4*i:]))
	}
	if !unit(v, len(v)) {
		return errInvalid
	}
	return nil
}

func dot(a, b []float32) float64 {
	var score float64
	for i, x := range a {
		score += float64(x) * float64(b[i])
	}
	return min(1, max(-1, score))
}

type anchor struct {
	person string
	vector [faceDim]float32
}

// Match the target anchor, falling back to its first remaining face after
// a split or replacement. Avoid chains of nearest neighbours, where A
// resembles B and B resembles C but A and C are different people. Keep
// just one vector per person in memory.
func (s *Store) loadAnchors(ctx context.Context, tx *sql.Tx) ([]anchor, int64, error) {
	var version int64
	if err := tx.QueryRowContext(ctx, "PRAGMA data_version").Scan(&version); err != nil {
		return nil, 0, err
	}
	// data_version changes on commits from any other connection.
	if s.anchors != nil && s.version == version {
		return s.anchors, version, nil
	}
	rows, err := tx.QueryContext(ctx, "SELECT person_id,vector FROM representatives")
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []anchor
	for rows.Next() {
		var a anchor
		var b sql.RawBytes
		if err := rows.Scan(&a.person, &b); err != nil {
			return nil, 0, err
		}
		if err := unpack(a.vector[:], b); err != nil {
			return nil, 0, err
		}
		out = append(out, a)
	}
	return out, version, rows.Err()
}

// Evaluate the whole frame against the same prior set before adding anyone.
// A match must be unambiguous in both directions: the next closest person
// AND the next closest face in this frame must be sufficiently far behind.
func match(faces []Face, anchors []anchor) []string {
	ids := make([]string, len(faces))
	// Similar faces that co-occur are evidence that this model cannot
	// reliably distinguish the pair. Neither inherits an existing name.
	ambiguous := make([]bool, len(faces))
	for i, face := range faces {
		for j := range i {
			if dot(face.Vector, faces[j].Vector) >= lookAlikes {
				ambiguous[i], ambiguous[j] = true, true
			}
		}
	}
	for i, face := range faces {
		if ambiguous[i] {
			continue
		}
		first, second, index := -1.0, -1.0, -1
		for j := range anchors {
			score := dot(face.Vector, anchors[j].vector[:])
			if score > first {
				second, first, index = first, score, j
			} else if score > second {
				second = score
			}
		}
		if first < minSimilarity || first-second < minLead {
			continue
		}
		ids[i] = anchors[index].person
		for j, other := range faces {
			if i != j && first-dot(other.Vector, anchors[index].vector[:]) < minLead {
				ids[i] = ""
				break
			}
		}
	}
	return ids
}
