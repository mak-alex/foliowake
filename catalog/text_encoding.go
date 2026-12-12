package catalog

import (
	"context"
	"database/sql"
	"errors"
	"libreshelf/format"
)

// SetTextEncoding сохраняет выбор для одной TXT-книги независимо от состояния чтения.
func (s *Store) SetTextEncoding(ctx context.Context, id, encoding string) error {
	if !format.ValidTextEncoding(encoding) {
		return errors.New("неподдерживаемая кодировка TXT")
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	result, err := s.db.ExecContext(ctx, `UPDATE books SET text_encoding=? WHERE id=? AND format IN ('txt','text')`, encoding, id)
	if err != nil {
		return err
	}
	changed, err := result.RowsAffected()
	if err == nil && changed == 0 {
		return sql.ErrNoRows
	}
	return err
}
