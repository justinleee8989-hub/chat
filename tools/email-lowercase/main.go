// Command email-lowercase stores every email the way the server now looks it up:
// trimmed and in lower case. Accounts registered before that with capitals in
// their address could no longer sign in by email.
//
// It only reports by default; -apply writes. Addresses stored for more than one
// user once lowered are listed and left alone, and the command then exits with
// an error, for someone to decide which account keeps the address. It can be run
// again at any time: what is already lower case is not touched.
//
//	go run ./tools/email-lowercase -c ./config          # report
//	go run ./tools/email-lowercase -c ./config -apply   # write
package main

import (
	"context"
	"flag"
	"fmt"
	"sort"

	"github.com/openimsdk/chat/pkg/common/config"
	"github.com/openimsdk/chat/pkg/common/constant"
	"github.com/openimsdk/chat/pkg/protocol/chat"
	"github.com/openimsdk/tools/db/mongoutil"
	"github.com/openimsdk/tools/system/program"
	"github.com/openimsdk/tools/utils/runtimeenv"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

const (
	attributeCollection  = "attribute"
	credentialCollection = "credential"
)

// row is one stored email (never empty): an attribute's email, or an email
// credential's account. Source names where it is kept.
type row struct {
	Source string
	UserID string
	Email  string
}

// change lowers one user's stored email.
type change struct {
	Source string
	UserID string
	From   string
	To     string
}

// conflict is one lower-case address stored for more than one user: those rows
// are left alone, for someone to decide which account keeps the address.
type conflict struct {
	Email string
	Users []string
}

// plan lists the rows whose email is not stored the way the server now looks it
// up, and the addresses that only differ in case between users. Rows of a
// conflicting address are never changed. Running it again on its own result
// finds nothing to change.
func plan(rows []row) ([]change, []conflict) {
	users := map[string]map[string]bool{}
	for _, r := range rows {
		key := chat.NormalizeEmail(r.Email)
		if users[key] == nil {
			users[key] = map[string]bool{}
		}
		users[key][r.UserID] = true
	}
	var conflicts []conflict
	for email, set := range users {
		if len(set) < 2 {
			continue
		}
		list := make([]string, 0, len(set))
		for user := range set {
			list = append(list, user)
		}
		sort.Strings(list)
		conflicts = append(conflicts, conflict{Email: email, Users: list})
	}
	sort.Slice(conflicts, func(i, j int) bool { return conflicts[i].Email < conflicts[j].Email })
	var changes []change
	for _, r := range rows {
		to := chat.NormalizeEmail(r.Email)
		if to == r.Email || len(users[to]) > 1 {
			continue
		}
		changes = append(changes, change{Source: r.Source, UserID: r.UserID, From: r.Email, To: to})
	}
	return changes, conflicts
}

// target is where emails are kept: the collection, the field, and which of its
// documents hold an email.
type target struct {
	coll   *mongo.Collection
	field  string
	filter bson.M
}

func rows(ctx context.Context, source string, t target) ([]row, error) {
	cursor, err := t.coll.Find(ctx, t.filter, options.Find().SetProjection(bson.M{"user_id": 1, t.field: 1}))
	if err != nil {
		return nil, err
	}
	defer cursor.Close(ctx)
	var result []row
	for cursor.Next(ctx) {
		var doc bson.M
		if err := cursor.Decode(&doc); err != nil {
			return nil, err
		}
		user, _ := doc["user_id"].(string)
		email, _ := doc[t.field].(string)
		if email != "" {
			result = append(result, row{Source: source, UserID: user, Email: email})
		}
	}
	return result, cursor.Err()
}

func run() error {
	configDir := flag.String("c", "config", "configuration dir")
	apply := flag.Bool("apply", false, "write the changes (default: only report them)")
	flag.Parse()

	mongoConfig := &config.Mongo{}
	if err := config.Load(*configDir, config.MongodbConfigFileName, config.EnvPrefixMap[config.MongodbConfigFileName], runtimeenv.RuntimeEnvironment(), mongoConfig); err != nil {
		return err
	}
	ctx := context.Background()
	client, err := mongoutil.NewMongoDB(ctx, mongoConfig.Build())
	if err != nil {
		return err
	}
	db := client.GetDB()
	targets := map[string]target{
		attributeCollection:  {coll: db.Collection(attributeCollection), field: "email", filter: bson.M{"email": bson.M{"$ne": ""}}},
		credentialCollection: {coll: db.Collection(credentialCollection), field: "account", filter: bson.M{"type": constant.CredentialEmail}},
	}

	var all []row
	for _, source := range []string{attributeCollection, credentialCollection} {
		found, err := rows(ctx, source, targets[source])
		if err != nil {
			return err
		}
		all = append(all, found...)
	}
	changes, conflicts := plan(all)

	for _, c := range changes {
		fmt.Printf("%s user %s: %q -> %q\n", c.Source, c.UserID, c.From, c.To)
	}
	for _, c := range conflicts {
		fmt.Printf("CONFLICT %q is stored for users %v: left alone\n", c.Email, c.Users)
	}
	fmt.Printf("%d to lower, %d conflicting addresses\n", len(changes), len(conflicts))

	if *apply {
		for _, c := range changes {
			t := targets[c.Source]
			// Only the row still holding what was read: one changed meanwhile is skipped.
			filter := bson.M{"user_id": c.UserID}
			for key, value := range t.filter {
				filter[key] = value
			}
			filter[t.field] = c.From
			res, err := t.coll.UpdateOne(ctx, filter, bson.M{"$set": bson.M{t.field: c.To}})
			if err != nil {
				return fmt.Errorf("%s user %s: %w", c.Source, c.UserID, err)
			}
			if res.ModifiedCount != 1 {
				fmt.Printf("%s user %s changed meanwhile: skipped\n", c.Source, c.UserID)
			}
		}
		fmt.Printf("applied %d\n", len(changes))
	} else if len(changes) > 0 {
		fmt.Println("nothing written: run again with -apply to write")
	}
	if len(conflicts) > 0 {
		return fmt.Errorf("%d addresses are stored for more than one user", len(conflicts))
	}
	return nil
}

func main() {
	if err := run(); err != nil {
		program.ExitWithError(err)
	}
}
