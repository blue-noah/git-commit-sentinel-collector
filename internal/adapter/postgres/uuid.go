package postgres

import (
	"fmt"
	"uuid"
)

func parseUUID(s string, dst *uuid.UUID) error {
	u, err := uuid.Parse(s)
	if err != nil {
		return fmt.Errorf("reading uuid from database: %w", err)
	}
	*dst = u
	return nil
}
