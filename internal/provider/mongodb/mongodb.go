package mongodb

import (
	"context"
	"errors"
	"sort"
	"time"

	"github.com/yourname/lazydb/internal/provider"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

type Provider struct{}

func New() Provider { return Provider{} }

func (Provider) Name() string { return "mongodb" }

func (Provider) Connect(_ context.Context, uri string) (provider.Session, error) {
	opts := options.Client().ApplyURI(uri)
	if err := opts.Validate(); err != nil {
		return nil, errors.New("invalid MongoDB connection settings")
	}
	client, err := mongo.Connect(opts)
	if err != nil {
		return nil, errors.New("could not initialize MongoDB connection")
	}
	return &session{client}, nil
}

type session struct{ client *mongo.Client }

func (s *session) Ping(ctx context.Context) error  { return s.client.Ping(ctx, nil) }
func (s *session) Close(ctx context.Context) error { return s.client.Disconnect(ctx) }

func (s *session) ListDatabases(ctx context.Context) ([]string, error) {
	names, err := s.client.ListDatabaseNames(ctx, bson.D{}, options.ListDatabases().SetAuthorizedDatabases(true))
	sort.Strings(names)
	return names, err
}

func (s *session) ListObjects(ctx context.Context, database string) ([]provider.Object, error) {
	if database == "" {
		return nil, errors.New("set a MongoDB database in the connection profile")
	}
	names, err := s.client.Database(database).ListCollectionNames(ctx, bson.D{}, options.ListCollections().SetAuthorizedCollections(true))
	if err != nil {
		return nil, err
	}
	sort.Strings(names)
	objects := make([]provider.Object, 0, len(names))
	for _, name := range names {
		objects = append(objects, provider.Object{Name: name, Type: "collection"})
	}
	return objects, nil
}

func parseCommand(text string, maxRows int) (bson.D, error) {
	var command bson.D
	if err := bson.UnmarshalExtJSON([]byte(text), false, &command); err != nil || len(command) == 0 {
		return nil, errors.New("enter a MongoDB Extended JSON command object")
	}
	if command[0].Key != "find" && command[0].Key != "aggregate" {
		return nil, errors.New("command must start with find or aggregate")
	}
	seen := make(map[string]bool, len(command))
	cursorIndex := -1
	for i, element := range command {
		if seen[element.Key] {
			return nil, errors.New("duplicate MongoDB command field: " + element.Key)
		}
		seen[element.Key] = true
		switch element.Key {
		case "cursor":
			cursorIndex = i
		case "pipeline":
			if command[0].Key != "aggregate" {
				continue
			}
			pipeline, ok := element.Value.(bson.A)
			if !ok {
				return nil, errors.New("aggregate pipeline must be an array")
			}
			for _, value := range pipeline {
				stage, ok := value.(bson.D)
				if !ok || len(stage) != 1 {
					return nil, errors.New("each aggregation stage must have one field")
				}
				if stage[0].Key == "$out" || stage[0].Key == "$merge" {
					return nil, errors.New("aggregation write stages are disabled")
				}
			}
		}
	}
	// Leave a row of lookahead to distinguish a full page from truncation.
	batch := int64(maxRows) + 1
	capBatch := func(doc bson.D) bson.D {
		for i, element := range doc {
			if element.Key != "batchSize" {
				continue
			}
			switch size := element.Value.(type) {
			case int32:
				if int64(size) > batch {
					doc[i].Value = batch
				}
			case int64:
				if size > batch {
					doc[i].Value = batch
				}
			}
			return doc
		}
		return append(doc, bson.E{Key: "batchSize", Value: batch})
	}
	if command[0].Key == "find" {
		return capBatch(command), nil
	}
	if cursorIndex < 0 {
		return append(command, bson.E{Key: "cursor", Value: capBatch(nil)}), nil
	}
	cursor, ok := command[cursorIndex].Value.(bson.D)
	if !ok {
		return nil, errors.New("aggregate cursor must be an object")
	}
	command[cursorIndex].Value = capBatch(cursor)
	return command, nil
}

func (s *session) Execute(ctx context.Context, q provider.Query) (*provider.Result, error) {
	if q.Database == "" {
		return nil, errors.New("set a MongoDB database in the connection profile")
	}
	command, err := parseCommand(q.Text, q.Limit())
	if err != nil {
		return nil, err
	}
	cursor, err := s.client.Database(q.Database).RunCommandCursor(ctx, command)
	if err != nil {
		return nil, err
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		_ = cursor.Close(cleanup)
	}()
	result := &provider.Result{Documents: make([]map[string]any, 0)}
	var snapshots []bson.Raw
	if collection := editableCollection(command); collection != "" {
		result.Edit = func(row int) (provider.RecordEdit, error) {
			return s.documentEdit(q.Database, collection, snapshots[row])
		}
	}
	for cursor.Next(ctx) {
		if len(result.Documents) == q.Limit() {
			result.Truncated = true
			break
		}
		var document map[string]any
		if err := cursor.Decode(&document); err != nil {
			return nil, err
		}
		result.Documents = append(result.Documents, document)
		if result.Edit != nil {
			snapshots = append(snapshots, append(bson.Raw(nil), cursor.Current...))
		}
	}
	if err := cursor.Err(); err != nil {
		return nil, err
	}
	return result, nil
}

func editableCollection(command bson.D) string {
	if len(command) == 0 || command[0].Key != "find" {
		return ""
	}
	for _, field := range command[1:] {
		switch field.Key {
		case "filter", "sort", "skip", "limit", "batchSize", "singleBatch", "collation", "hint", "maxTimeMS", "comment":
		default:
			return ""
		}
	}
	name, _ := command[0].Value.(string)
	return name
}
