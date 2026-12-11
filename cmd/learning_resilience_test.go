package main

import (
	"bytes"
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/abhinavxd/libredesk/internal/learning"
	"github.com/jmoiron/sqlx"
	"github.com/zerodha/logf"
)

// Deliberately inert connector: if a worker unexpectedly reaches it, no network
// is possible and a synthetic transport failure is returned.
type offlineLearningConnector struct{ calls *atomic.Int32 }

func (c offlineLearningConnector) Connect(context.Context) (driver.Conn, error) {
	c.calls.Add(1)
	return nil, driver.ErrBadConn
}
func (c offlineLearningConnector) Driver() driver.Driver { return offlineLearningDriver{} }

type offlineLearningDriver struct{}

func (offlineLearningDriver) Open(string) (driver.Conn, error) { return nil, driver.ErrBadConn }

func TestLearningStartupWithUnavailableSeparatePools(t *testing.T) {
	clearOptionalIntegrationEnvironment(t)
	k := loadOptionalIntegrationTOML(t, `[ai_learning]
database_dsn="postgres://synthetic:synthetic@learning.invalid/learning?sslmode=verify-full"
case_publisher_enabled=true
case_publisher_database_dsn="postgres://synthetic:synthetic@publisher.invalid/publisher?sslmode=verify-full"
embedding_endpoint="https://synthetic.example.invalid/embeddings"
embedding_token="synthetic-test-authorization"
`)
	previous := ko
	ko = k
	t.Cleanup(func() { ko = previous })
	opens := 0
	var dials atomic.Int32
	opener := func(_ string, maxOpen int) (*sqlx.DB, error) {
		opens++
		if maxOpen != 4 && maxOpen != 2 {
			t.Fatal("wrong pool bound")
		}
		return sqlx.NewDb(sql.OpenDB(offlineLearningConnector{&dials}), "inert"), nil
	}
	m, stop := initLearningWithPools(context.Background(), nil, opener)
	stop()
	stop()
	if m == nil || m.Availability.State() != learning.TemporarilyUnavailable || opens != 2 || dials.Load() != 0 {
		t.Fatal("startup dialed or did not retain both pools")
	}
}

func TestLearningLocalInvalidConfigurationStillFailsClosed(t *testing.T) {
	for _, body := range []string{
		"[ai_learning]\ndatabase_dsn=\"\"\ncase_publisher_enabled=true\n",
		"[ai_learning]\ndatabase_dsn=\"\"\nembedding_token=\"synthetic-private-value\"\n",
		"[ai_learning]\ndatabase_dsn=\"synthetic\"\nembedding_token=\"synthetic-private-value\"\n",
	} {
		t.Run("invalid", func(t *testing.T) {
			clearOptionalIntegrationEnvironment(t)
			k := loadOptionalIntegrationTOML(t, body)
			previous := ko
			ko = k
			t.Cleanup(func() { ko = previous })
			defer func() {
				v := recover()
				if v == nil || strings.Contains(v.(string), "synthetic-private-value") {
					t.Fatal("invalid configuration accepted or disclosed")
				}
			}()
			_, stop := initLearningWithPools(context.Background(), nil, func(string, int) (*sqlx.DB, error) {
				t.Fatal("invalid configuration opened pool")
				return nil, errors.New("unreachable")
			})
			stop()
		})
	}
}

func TestLearningAvailabilityLogsWhitelistStatesAndServices(t *testing.T) {
	var output bytes.Buffer
	lo := logf.New(logf.Opts{Writer: &output})
	reportLearningAvailability(&lo, "SYNTHETIC_PRIVATE_DETAIL", learning.AvailabilityState("SYNTHETIC_PRIVATE_DETAIL"))
	reportLearningFailure(&lo, "database_open", &learning.AvailabilityError{State: learning.AvailabilityState("SYNTHETIC_PRIVATE_DETAIL")})
	if strings.Contains(output.String(), "SYNTHETIC_PRIVATE_DETAIL") {
		t.Fatal("untrusted availability diagnostic disclosed")
	}
}

func TestLearningPublisherConstructionFailureClosesLearningPool(t *testing.T) {
	clearOptionalIntegrationEnvironment(t)
	k := loadOptionalIntegrationTOML(t, `[ai_learning]
database_dsn="postgres://synthetic:synthetic@learning.invalid/learning?sslmode=verify-full"
case_publisher_enabled=true
case_publisher_database_dsn="postgres://synthetic:synthetic@publisher.invalid/publisher?sslmode=verify-full"
embedding_endpoint="https://synthetic.example.invalid/embeddings"
embedding_token="synthetic-test-authorization"
`)
	previous := ko
	ko = k
	t.Cleanup(func() { ko = previous })
	var first *sqlx.DB
	var dials atomic.Int32
	calls := 0
	defer func() {
		if recover() == nil || first == nil {
			t.Fatal("local publisher construction error accepted")
		}
		defer first.Close()
		if first.PingContext(context.Background()) == nil || dials.Load() != 0 {
			t.Fatal("learning pool leaked after publisher configuration failure")
		}
	}()
	_, stop := initLearningWithPools(context.Background(), nil, func(string, int) (*sqlx.DB, error) {
		calls++
		if calls == 2 {
			return nil, &learning.AvailabilityError{State: learning.ConfigurationError}
		}
		first = sqlx.NewDb(sql.OpenDB(offlineLearningConnector{&dials}), "inert")
		return first, nil
	})
	stop()
}
