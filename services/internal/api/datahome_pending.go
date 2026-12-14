package api

import (
	"context"
	"errors"

	"github.com/quannh0308/ceap/services/internal/api/gen"
)

var errDataHomePending = errors.New("milestone 35 data home is not built yet")

func (s *Server) GetDataHome(context.Context, gen.GetDataHomeRequestObject) (gen.GetDataHomeResponseObject, error) {
	return nil, errDataHomePending
}

func (s *Server) ListDatasetProducts(context.Context, gen.ListDatasetProductsRequestObject) (gen.ListDatasetProductsResponseObject, error) {
	return nil, errDataHomePending
}

func (s *Server) GetDatasetCustomers(context.Context, gen.GetDatasetCustomersRequestObject) (gen.GetDatasetCustomersResponseObject, error) {
	return nil, errDataHomePending
}

func (s *Server) ListDatasetActions(context.Context, gen.ListDatasetActionsRequestObject) (gen.ListDatasetActionsResponseObject, error) {
	return nil, errDataHomePending
}

func (s *Server) StartDatasetAction(context.Context, gen.StartDatasetActionRequestObject) (gen.StartDatasetActionResponseObject, error) {
	return nil, errDataHomePending
}

func (s *Server) GetDatasetStatusColumns(context.Context, gen.GetDatasetStatusColumnsRequestObject) (gen.GetDatasetStatusColumnsResponseObject, error) {
	return nil, errDataHomePending
}

func (s *Server) SetDatasetStatusColumns(context.Context, gen.SetDatasetStatusColumnsRequestObject) (gen.SetDatasetStatusColumnsResponseObject, error) {
	return nil, errDataHomePending
}
