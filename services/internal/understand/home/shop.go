package home

import (
	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/understand/business"
)

func findShop(g business.Group) Shop {
	if r, ok := business.FindReviewRoles(g); ok {
		return shopFromReviews(g, r)
	}
	for _, t := range g.Tables {
		if s, ok := shopFromLines(t); ok {
			s.fillProducts(g)
			return s
		}
	}
	return Shop{}
}

func shopFromReviews(g business.Group, r business.ReviewRoles) Shop {
	s := Shop{Orders: r.Orders.Dataset, Lines: r.Lines.Dataset, Reviews: r.Reviews.Dataset,
		OrderKey: r.Key, Status: r.Status, Done: r.Done, Buyer: r.Person, DeliveredAt: r.At, OrderedAt: r.Orders.Time, Item: r.Item}
	s.Score = pick(r.Reviews, business.IsScore)
	s.Amount = pick(r.Lines, isAmount)
	s.Quantity = pick(r.Lines, named(quantityName))
	if r.People != nil {
		s.People, s.PeopleKey = r.People.Dataset, r.Person
		s.Person = pick(*r.People, func(c dataset.ColumnProfile) bool { return personName.MatchString(plain(c.Name)) && c.Name != r.Person })
		s.Region = pick(*r.People, isRegion)
	}
	if s.OrderedAt == "" {
		s.OrderedAt = r.At
	}
	s.fillProducts(g)
	return s
}

func shopFromLines(t business.Table) (Shop, bool) {
	item := itemColumn(t)
	if item == "" && len(t.Key) == 1 && itemName.MatchString(plain(t.Key[0])) {
		item = t.Key[0]
	}
	if item == "" || t.Time == "" {
		return Shop{}, false
	}
	s := Shop{Lines: t.Dataset, Item: item, OrderedAt: t.Time, Amount: pick(t, isAmount), Quantity: pick(t, named(quantityName))}
	s.Buyer = pick(t, func(c dataset.ColumnProfile) bool { return personName.MatchString(plain(c.Name)) && c.Name != item })
	s.Region = pick(t, isRegion)
	s.Name = pick(t, func(c dataset.ColumnProfile) bool {
		return c.Name != item && c.Type == "string" && itemLabel.MatchString(plain(c.Name))
	})
	for _, k := range t.Key {
		if k != item {
			s.OrderKey = k
		}
	}
	if s.OrderKey == "" {
		s.OrderKey = pick(t, func(c dataset.ColumnProfile) bool {
			return c.Name != item && orderName.MatchString(plain(c.Name)) && !business.IsTime(c) && c.DistinctCount >= business.MinSupport
		})
	}
	if s.OrderKey == "" {
		s.OrderKey = pick(t, func(c dataset.ColumnProfile) bool {
			return c.Name != item && c.Name != s.Buyer && c.Type == "string" && c.DistinctCount >= business.MinSupport
		})
	}
	return s, s.OrderKey != ""
}

func (s *Shop) fillProducts(g business.Group) {
	for _, t := range g.Tables {
		if len(t.Key) == 1 && t.Key[0] == s.Item && t.Dataset != s.Lines {
			s.Products = t.Dataset
			s.Photos = pick(t, func(c dataset.ColumnProfile) bool { return photoName.MatchString(plain(c.Name)) })
			s.Category = pick(t, func(c dataset.ColumnProfile) bool {
				return categoryName.MatchString(plain(c.Name)) && c.Type == "string"
			})
			return
		}
	}
}

func isAmount(c dataset.ColumnProfile) bool {
	return c.Mean != nil && amountName.MatchString(plain(c.Name)) && !business.IsTime(c)
}

func isRegion(c dataset.ColumnProfile) bool {
	return regionName.MatchString(plain(c.Name)) && c.Type == "string" && c.DistinctCount >= 2 && c.DistinctCount <= 300
}

func (s Shop) HasItems() bool { return s.Lines != "" && s.Item != "" }

func (s Shop) HasBuyers() bool { return s.Lines != "" && s.Buyer != "" }
