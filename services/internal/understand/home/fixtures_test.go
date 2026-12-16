package home

import (
	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/understand/business"
)

func ptr[T any](v T) *T { return &v }

func col(name, typ string, distinct, rows, nulls int64) dataset.ColumnProfile {
	return dataset.ColumnProfile{Name: name, Type: typ, DistinctCount: distinct, RowCount: rows, NullCount: nulls, NonNullCount: rows - nulls}
}

func timeCol(name string, rows, nulls int64) dataset.ColumnProfile {
	c := col(name, "string", rows/2, rows, nulls)
	c.Min, c.Max = ptr("2016-09-04 21:15:19"), ptr("2018-10-17 17:30:18")
	return c
}

func numCol(name string, distinct, rows, nulls int64, top ...dataset.TopValue) dataset.ColumnProfile {
	c := col(name, "bigint", distinct, rows, nulls)
	c.Mean, c.TopValues = ptr(2.0), top
	return c
}

func scoreCol(name string, rows int64) dataset.ColumnProfile {
	c := col(name, "bigint", 5, rows, 0)
	c.Mean, c.Min, c.Max = ptr(4.1), ptr("1"), ptr("5")
	return c
}

func olistGroup() business.Group {
	status := col("order_status", "string", 8, 99441, 0)
	status.TopValues = []dataset.TopValue{{Value: "delivered", Count: 96478}, {Value: "shipped", Count: 1107}}
	orders := business.Table{Dataset: "olist_orders_full", Version: 1, Rows: 99441, Key: []string{"order_id"}, Time: "order_purchase_timestamp",
		Columns: []dataset.ColumnProfile{col("order_id", "string", 99441, 99441, 0), col("customer_id", "string", 99441, 99441, 0), status,
			timeCol("order_purchase_timestamp", 99441, 0), timeCol("order_delivered_carrier_date", 99441, 1783),
			timeCol("order_delivered_customer_date", 99441, 2965), timeCol("order_estimated_delivery_date", 99441, 0)}}
	price := col("price", "double", 5968, 112650, 0)
	price.Mean = ptr(120.6)
	items := business.Table{Dataset: "olist_order_items", Version: 2, Rows: 112650, Key: []string{"order_id", "order_item_id"}, Time: "shipping_limit_date",
		Columns: []dataset.ColumnProfile{col("order_id", "string", 98666, 112650, 0), numCol("order_item_id", 21, 112650, 0),
			col("product_id", "string", 32951, 112650, 0), col("seller_id", "string", 3095, 112650, 0), timeCol("shipping_limit_date", 112650, 0), price}}
	products := business.Table{Dataset: "olist_products", Version: 2, Rows: 32951, Key: []string{"product_id"},
		Columns: []dataset.ColumnProfile{col("product_id", "string", 32951, 32951, 0), col("product_category_name", "string", 73, 32951, 610),
			numCol("product_photos_qty", 19, 32951, 610, dataset.TopValue{Value: "1", Count: 16489}, dataset.TopValue{Value: "2", Count: 6263})}}
	reviews := business.Table{Dataset: "olist_order_reviews", Version: 1, Rows: 99224, Key: []string{"review_id", "order_id"}, Time: "review_creation_date",
		Columns: []dataset.ColumnProfile{col("review_id", "string", 98410, 99224, 0), col("order_id", "string", 98673, 99224, 0),
			scoreCol("review_score", 99224), col("review_comment_message", "string", 36159, 99224, 58247), timeCol("review_creation_date", 99224, 0)}}
	state := col("customer_state", "string", 27, 99441, 0)
	state.TopValues = []dataset.TopValue{{Value: "SP", Count: 41746}, {Value: "RJ", Count: 12852}}
	customers := business.Table{Dataset: "olist_customers", Version: 2, Rows: 99441, Key: []string{"customer_id"},
		Notes: &business.Notes{PII: []string{"customer_unique_id", "customer_city"}},
		Columns: []dataset.ColumnProfile{col("customer_id", "string", 99441, 99441, 0), col("customer_unique_id", "string", 96096, 99441, 0),
			col("customer_city", "string", 4119, 99441, 0), state}}
	g := business.Group{Main: "olist_orders_full", Tables: []business.Table{orders, items, products, reviews, customers}}
	g.Links = business.FindLinks(g.Tables)
	return g
}

func retailGroup() business.Group {
	qty := numCol("quantity", 700, 1000, 0)
	price := col("unit_price", "double", 600, 1000, 0)
	price.Mean = ptr(4.6)
	country := col("country", "string", 38, 1000, 0)
	country.TopValues = []dataset.TopValue{{Value: "United Kingdom", Count: 919}}
	t := business.Table{Dataset: "online_retail_full", Version: 1, Rows: 1000, Key: []string{"invoice", "stock_code"}, Time: "invoice_date",
		Columns: []dataset.ColumnProfile{col("invoice", "string", 400, 1000, 0), col("stock_code", "string", 300, 1000, 0),
			col("description", "string", 300, 1000, 4), qty, timeCol("invoice_date", 1000, 0), price, col("customer_id", "string", 200, 1000, 250), country}}
	return business.Group{Main: "online_retail_full", Tables: []business.Table{t}}
}

func paysimGroup() business.Group {
	t := business.Table{Dataset: "paysim", Version: 1, Rows: 1000, Key: []string{"step", "name_orig"},
		Columns: []dataset.ColumnProfile{numCol("step", 700, 1000, 0), col("name_orig", "string", 990, 1000, 0), col("type", "string", 5, 1000, 0)}}
	return business.Group{Main: "paysim", Tables: []business.Table{t}}
}
