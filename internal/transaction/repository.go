package transaction

import (
	"context"

	"github.com/example/ledgerflow/internal/domain"
)

type Repository interface {
	Create(context.Context, domain.Transaction) (domain.Transaction, bool, error)
	CreateRefund(context.Context, domain.Transaction) (domain.Transaction, bool, error)
	GetByID(context.Context, string) (domain.Transaction, error)
	List(context.Context, domain.ListFilter) (domain.TransactionPage, error)
	Ping(context.Context) error
}
