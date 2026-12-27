package admin

import (
	"errors"
	"fmt"
	"testing"

	"github.com/go-sql-driver/mysql"
	"github.com/stretchr/testify/assert"
)

func TestRejectedValueMessage(t *testing.T) {
	duplicate := &mysql.MySQLError{Number: 1062, Message: "Duplicate entry"}
	assert.NotEmpty(t, rejectedValueMessage(duplicate))
	assert.NotEmpty(t, rejectedValueMessage(fmt.Errorf("wrapped: %w", duplicate)))
	assert.NotEmpty(t, rejectedValueMessage(&mysql.MySQLError{Number: 1406, Message: "Data too long"}))

	// These may succeed when retried
	assert.Empty(t, rejectedValueMessage(&mysql.MySQLError{Number: 1205, Message: "Lock wait timeout"}))
	assert.Empty(t, rejectedValueMessage(errors.New("connection reset")))
}
