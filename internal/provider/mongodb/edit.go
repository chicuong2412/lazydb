package mongodb

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/yourname/lazydb/internal/provider"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"go.mongodb.org/mongo-driver/v2/mongo/writeconcern"
)

func (s *session) Preview(ctx context.Context, database string, object provider.Object, limit int) (*provider.Result, error) {
	name, _ := json.Marshal(object.Name)
	q := provider.Query{Database: database, MaxRows: limit}
	q.Text = fmt.Sprintf(`{"find":%s,"limit":%d}`, name, q.Limit())
	return s.Execute(ctx, q)
}

func (s *session) documentEdit(database, collection string, original bson.Raw) (provider.RecordEdit, error) {
	id, err := original.LookupErr("_id")
	if err != nil {
		return provider.RecordEdit{}, errors.New("document has no _id")
	}
	text, err := bson.MarshalExtJSONIndent(original, true, false, "", "  ")
	if err != nil {
		return provider.RecordEdit{}, err
	}
	if roundTrip, err := parseDocument(string(text)); err != nil || !bytes.Equal(roundTrip, original) {
		return provider.RecordEdit{}, errors.New("document cannot be safely edited as Extended JSON")
	}
	return provider.RecordEdit{Label: database + "." + collection, Text: string(text), Save: func(ctx context.Context, draft string) error {
		next, err := parseDocument(draft)
		if err != nil {
			return err
		}
		nextID := next.Lookup("_id")
		if id.Type != nextID.Type || !bytes.Equal(id.Value, nextID.Value) {
			return errors.New("_id cannot change")
		}
		// Use literal BSON values, including for identifiers stored as documents.
		filter := bson.D{
			{Key: "_id", Value: bson.D{{Key: "$eq", Value: id}}},
			{Key: "$expr", Value: bson.D{{Key: "$eq", Value: bson.A{"$$ROOT", bson.D{{Key: "$literal", Value: original}}}}}},
		}
		coll := s.client.Database(database).Collection(collection, options.Collection().SetWriteConcern(writeconcern.Majority()))
		result, err := coll.ReplaceOne(ctx, filter, next, options.Replace().SetCollation(&options.Collation{Locale: "simple"}))
		if err != nil {
			return err
		}
		if result.MatchedCount != 1 {
			return errors.New("document changed or was removed; refresh preview before editing")
		}
		return nil
	}}, nil
}

func parseDocument(text string) (bson.Raw, error) {
	var doc bson.D
	if !json.Valid([]byte(text)) || bson.UnmarshalExtJSON([]byte(text), false, &doc) != nil || doc == nil {
		return nil, errors.New("enter one MongoDB Extended JSON document")
	}
	if !uniqueFields(doc) {
		return nil, errors.New("document contains duplicate field names")
	}
	return bson.Marshal(doc)
}

func uniqueFields(value any) bool {
	switch v := value.(type) {
	case bson.D:
		seen := make(map[string]bool, len(v))
		for _, e := range v {
			if seen[e.Key] || !uniqueFields(e.Value) {
				return false
			}
			seen[e.Key] = true
		}
	case bson.A:
		for _, item := range v {
			if !uniqueFields(item) {
				return false
			}
		}
	}
	return true
}
