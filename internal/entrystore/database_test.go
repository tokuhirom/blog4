package entrystore

import (
	"errors"
	"fmt"
	"testing"

	"github.com/go-sql-driver/mysql"
	"github.com/stretchr/testify/assert"
)

func TestRejected(t *testing.T) {
	duplicate := &mysql.MySQLError{Number: 1062, Message: "Duplicate entry"}
	for _, err := range []error{
		duplicate,
		fmt.Errorf("wrapped: %w", duplicate),
		&mysql.MySQLError{Number: 1406, Message: "Data too long"},
	} {
		var got *RejectedError
		assert.ErrorAs(t, rejected(err), &got)
	}

	// These may succeed when retried
	for _, err := range []error{&mysql.MySQLError{Number: 1205, Message: "Lock wait timeout"}, errors.New("connection reset")} {
		assert.Equal(t, err, rejected(err))
	}
}
