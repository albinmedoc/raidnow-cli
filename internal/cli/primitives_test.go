package cli

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/albinmedoc/raidnow-cli/internal/domain"
	"github.com/albinmedoc/raidnow-cli/internal/metadata"
	"github.com/albinmedoc/raidnow-cli/internal/output"
	"github.com/albinmedoc/raidnow-cli/internal/upstream"
)

type primitiveCall struct {
	name      string
	token     string
	raidID    string
	trainer   domain.Trainer
	identity  domain.TrainerIdentity
	selection upstream.QueueSelection
	query     upstream.LobbyQuery
	hostInput upstream.HostLobbyInput
	pokemon   []string
	guestID   string
	options   upstream.CallOptions
}

type stubRaidOperations struct {
	calls        []primitiveCall
	err          error
	createErr    error
	pollErr      error
	cancelErr    error
	checkErr     error
	poll         domain.QueuePoll
	polls        []domain.QueuePoll
	check        domain.QueueCheck
	raids        []domain.Raid
	bosses       []domain.RaidBoss
	found        *domain.Raid
	players      domain.RaidPlayers
	afterPoll    func(int)
	cancelCtxErr error
	checkCtxErr  error
}

func (stub *stubRaidOperations) ListCurrentRaidBosses(_ context.Context, token string, options upstream.CallOptions) ([]domain.RaidBoss, error) {
	stub.calls = append(stub.calls, primitiveCall{name: "bosses", token: token, options: options})
	return stub.bosses, stub.err
}

func (stub *stubRaidOperations) CreateMatching(_ context.Context, token string, trainer domain.Trainer, selection upstream.QueueSelection, options upstream.CallOptions) error {
	stub.calls = append(stub.calls, primitiveCall{name: "create", token: token, trainer: trainer, selection: selection, options: options})
	if stub.createErr != nil {
		return stub.createErr
	}
	return stub.err
}
func (stub *stubRaidOperations) PollMatching(_ context.Context, token string, selection upstream.QueueSelection, options upstream.CallOptions) (domain.QueuePoll, error) {
	stub.calls = append(stub.calls, primitiveCall{name: "poll", token: token, selection: selection, options: options})
	pollNumber := 0
	for _, call := range stub.calls {
		if call.name == "poll" {
			pollNumber++
		}
	}
	if stub.afterPoll != nil {
		stub.afterPoll(pollNumber)
	}
	if stub.pollErr != nil {
		return domain.QueuePoll{}, stub.pollErr
	}
	if pollNumber <= len(stub.polls) {
		return stub.polls[pollNumber-1], nil
	}
	return stub.poll, stub.err
}
func (stub *stubRaidOperations) CancelMatching(ctx context.Context, token string, options upstream.CallOptions) error {
	stub.calls = append(stub.calls, primitiveCall{name: "cancel", token: token, options: options})
	stub.cancelCtxErr = ctx.Err()
	if stub.cancelErr != nil {
		return stub.cancelErr
	}
	return stub.err
}
func (stub *stubRaidOperations) CheckMatching(ctx context.Context, token string, pokemon []string, options upstream.CallOptions) (domain.QueueCheck, error) {
	stub.calls = append(stub.calls, primitiveCall{name: "check", token: token, pokemon: pokemon, options: options})
	stub.checkCtxErr = ctx.Err()
	if stub.checkErr != nil {
		return domain.QueueCheck{}, stub.checkErr
	}
	return stub.check, stub.err
}
func (stub *stubRaidOperations) ListRaids(_ context.Context, token string, query upstream.LobbyQuery, options upstream.CallOptions) ([]domain.Raid, error) {
	stub.calls = append(stub.calls, primitiveCall{name: "list", token: token, query: query, options: options})
	return stub.raids, stub.err
}
func (stub *stubRaidOperations) JoinRaid(_ context.Context, token, raidID string, identity domain.TrainerIdentity, options upstream.CallOptions) error {
	stub.calls = append(stub.calls, primitiveCall{name: "join", token: token, raidID: raidID, identity: identity, options: options})
	return stub.err
}
func (stub *stubRaidOperations) FindRaid(_ context.Context, token, raidID string, options upstream.CallOptions) (*domain.Raid, error) {
	stub.calls = append(stub.calls, primitiveCall{name: "find", token: token, raidID: raidID, options: options})
	return stub.found, stub.err
}
func (stub *stubRaidOperations) ListRaidPlayers(_ context.Context, token, raidID string, options upstream.CallOptions) (domain.RaidPlayers, error) {
	stub.calls = append(stub.calls, primitiveCall{name: "players", token: token, raidID: raidID, options: options})
	return stub.players, stub.err
}
func (stub *stubRaidOperations) LeaveRaid(_ context.Context, token, raidID string, options upstream.CallOptions) error {
	stub.calls = append(stub.calls, primitiveCall{name: "leave", token: token, raidID: raidID, options: options})
	return stub.err
}
func (stub *stubRaidOperations) ReadyRaid(_ context.Context, token, raidID string, options upstream.CallOptions) error {
	stub.calls = append(stub.calls, primitiveCall{name: "ready", token: token, raidID: raidID, options: options})
	return stub.err
}
func (stub *stubRaidOperations) CreateHostedRaid(_ context.Context, token string, trainer domain.Trainer, input upstream.HostLobbyInput, options upstream.CallOptions) (domain.Raid, error) {
	stub.calls = append(stub.calls, primitiveCall{name: "host-create", token: token, trainer: trainer, hostInput: input, options: options})
	if stub.found != nil {
		return *stub.found, stub.err
	}
	return domain.Raid{}, stub.err
}
func (stub *stubRaidOperations) CloseHostedRaid(_ context.Context, token, raidID string, options upstream.CallOptions) error {
	stub.calls = append(stub.calls, primitiveCall{name: "host-close", token: token, raidID: raidID, options: options})
	return stub.err
}
func (stub *stubRaidOperations) StartHostedRaid(_ context.Context, token, raidID string, options upstream.CallOptions) error {
	stub.calls = append(stub.calls, primitiveCall{name: "host-start", token: token, raidID: raidID, options: options})
	return stub.err
}
func (stub *stubRaidOperations) KickHostedGuest(_ context.Context, token, raidID, guestID string, options upstream.CallOptions) error {
	stub.calls = append(stub.calls, primitiveCall{name: "host-kick", token: token, raidID: raidID, guestID: guestID, options: options})
	return stub.err
}

func runPrimitiveCommand(t *testing.T, operations RaidOperations, input string, args ...string) (string, error) {
	return runPrimitiveCommandWithMetadata(t, operations, &stubMetadataFetcher{catalog: testCatalog(t)}, input, args...)
}

type stubMetadataFetcher struct {
	catalog metadata.Catalog
	err     error
	calls   int
	panic   bool
}

func (stub *stubMetadataFetcher) Catalog(context.Context) (metadata.Catalog, error) {
	stub.calls++
	if stub.panic {
		panic("metadata fetch must not be called")
	}
	return stub.catalog, stub.err
}

func testCatalog(t *testing.T) metadata.Catalog {
	t.Helper()
	catalog, err := metadata.Parse([]byte(`<script>const aryPokemon={"150":{"en":"Armored Mewtwo","poke_raid_rank":"5","weather":["windy"]},"6_x":{"en":"Mega Charizard X","poke_raid_rank":"4","weather":["sunny","windy"]},"25":{"en":"Pikachu","poke_raid_rank":"1","weather":["rain"]},"ピカチュウ(太陽の冠)":{"en":"Pikachu sun crown","poke_raid_rank":"1","weather":["rain"]}}; const aryPokeRaid={"1":["25","ピカチュウ(太陽の冠)"],"4":["6_x"],"5":["150"]};</script>`))
	if err != nil {
		t.Fatal(err)
	}
	return catalog
}

func runPrimitiveCommandWithMetadata(t *testing.T, operations RaidOperations, fetcher *stubMetadataFetcher, input string, args ...string) (string, error) {
	t.Helper()
	var stdout bytes.Buffer
	command := NewRootCommandWithOptions(RootOptions{Bootstrap: &stubTokenBootstrapper{}, Publisher: &stubTrainerPublisher{}, Operations: operations, Metadata: fetcher, TokenFile: "-", RequestTimeout: 3 * time.Second})
	command.SetIn(strings.NewReader(input))
	command.SetOut(&stdout)
	command.SetErr(&bytes.Buffer{})
	command.SetArgs(args)
	err := command.Execute()
	return stdout.String(), err
}

func TestQueueJoinCallsCreateOnceAndRendersHumanSuccess(t *testing.T) {
	operations := &stubRaidOperations{}
	stdout, err := runPrimitiveCommand(t, operations, "opaque-token\n", "queue", "join", "--trainer-name", "Ash123", "--trainer-level", "50", "--trainer-country", "SE", "--trainer-code-file", protectedTrainerCodeFile(t, "123456789012"), "--rank", "5", "--pokemon", "150", "--rank", "mega", "--pokemon", "6_x", "--guest-score", "4", "--min-host-rating", "-1", "--host-country", "1", "--weather-boost", "2", "--host-level", "70")
	if err != nil || stdout != "Kön skapades.\n" {
		t.Fatalf("stdout=%q err=%v", stdout, err)
	}
	if len(operations.calls) != 1 {
		t.Fatalf("calls=%#v", operations.calls)
	}
	call := operations.calls[0]
	if call.name != "create" || call.token != "opaque-token" || call.trainer.CodeFormValue() != "123456789012" || call.options.Timeout != 3*time.Second || len(call.selection.Ranks) != 2 || call.selection.PokemonIDs[1] != "6_x" || call.selection.GuestEvalStar != "4" || call.selection.MinimumHostRating != -1 || call.selection.HostCountry != 1 || call.selection.WeatherBoost != 2 || call.selection.HostLevel != 70 {
		t.Fatalf("call=%+v", call)
	}
}

func TestQueueJoinUsesMatchingFilterDefaults(t *testing.T) {
	operations := &stubRaidOperations{}
	_, err := runPrimitiveCommand(t, operations, "opaque-token\n", "queue", "join", "--trainer-name", "Ash123", "--trainer-level", "50", "--trainer-country", "SE", "--trainer-code-file", protectedTrainerCodeFile(t, "123456789012"), "--rank", "5", "--pokemon", "150")
	if err != nil || len(operations.calls) != 1 {
		t.Fatalf("err=%v calls=%#v", err, operations.calls)
	}
	selection := operations.calls[0].selection
	if selection.MinimumHostRating != 3 || selection.HostCountry != 0 || selection.WeatherBoost != 0 || selection.HostLevel != 0 {
		t.Fatalf("selection=%+v", selection)
	}
}

func TestQueueJoinRejectsInvalidMatchingFiltersBeforeReadingSecrets(t *testing.T) {
	operations := &stubRaidOperations{}
	command := NewRootCommandWithOptions(RootOptions{Bootstrap: &stubTokenBootstrapper{}, Publisher: &stubTrainerPublisher{}, Operations: operations, TokenFile: "-", RequestTimeout: time.Second})
	command.SetIn(panicReader{})
	command.SetOut(&bytes.Buffer{})
	command.SetErr(&bytes.Buffer{})
	command.SetArgs([]string{"queue", "join", "--trainer-name", "Ash123", "--trainer-level", "50", "--trainer-country", "SE", "--trainer-code-file", protectedTrainerCodeFile(t, "123456789012"), "--rank", "5", "--pokemon", "150", "--host-country", "2"})
	err := command.Execute()
	if output.ExitCodeFor(err) != output.ExitInvalidArguments || len(operations.calls) != 0 {
		t.Fatalf("exit=%d calls=%#v err=%v", output.ExitCodeFor(err), operations.calls, err)
	}
}

func TestQueueStatusRendersNormalizedJSON(t *testing.T) {
	operations := &stubRaidOperations{poll: domain.QueuePoll{State: domain.QueueMatched, RaidID: "raid-7"}}
	stdout, err := runPrimitiveCommand(t, operations, "token\n", "--json", "queue", "status", "--rank", "5", "--pokemon", "150")
	if err != nil {
		t.Fatal(err)
	}
	want := "{\"schemaVersion\":1,\"ok\":true,\"command\":\"queue status\",\"status\":\"matched\",\"data\":{\"state\":\"matched\",\"raidId\":\"raid-7\"},\"warnings\":[]}\n"
	if stdout != want || len(operations.calls) != 1 || operations.calls[0].name != "poll" {
		t.Fatalf("stdout=%q calls=%#v", stdout, operations.calls)
	}
}

func TestQueueStatusRendersExactHumanStates(t *testing.T) {
	for _, testCase := range []struct {
		poll domain.QueuePoll
		want string
	}{
		{poll: domain.QueuePoll{State: domain.QueueWaiting}, want: "waiting\n"},
		{poll: domain.QueuePoll{State: domain.QueueMatched, RaidID: "raid-7"}, want: "matched raid-7\n"},
	} {
		stdout, err := runPrimitiveCommand(t, &stubRaidOperations{poll: testCase.poll}, "token\n", "queue", "status", "--rank", "5", "--pokemon", "150")
		if err != nil || stdout != testCase.want {
			t.Fatalf("stdout=%q want=%q err=%v", stdout, testCase.want, err)
		}
	}
}

func TestQueueCheckRendersExactHumanStatesAndCallsCheckOnce(t *testing.T) {
	for _, testCase := range []struct {
		present bool
		want    string
	}{
		{present: true, want: "present\n"},
		{present: false, want: "absent\n"},
	} {
		operations := &stubRaidOperations{check: domain.QueueCheck{Present: testCase.present}}
		stdout, err := runPrimitiveCommand(t, operations, "opaque-token\n", "queue", "check", "--pokemon", "150", "--pokemon", "6_x")
		if err != nil || stdout != testCase.want {
			t.Fatalf("present=%v stdout=%q err=%v", testCase.present, stdout, err)
		}
		if len(operations.calls) != 1 {
			t.Fatalf("calls=%#v", operations.calls)
		}
		call := operations.calls[0]
		if call.name != "check" || call.token != "opaque-token" || call.options.Timeout != 3*time.Second || len(call.pokemon) != 2 || call.pokemon[0] != "150" || call.pokemon[1] != "6_x" {
			t.Fatalf("call=%+v", call)
		}
	}
}

func TestQueueCheckRendersQueueCheckUnchangedAsJSON(t *testing.T) {
	priority := 2
	for _, testCase := range []struct {
		check domain.QueueCheck
		want  string
	}{
		{
			check: domain.QueueCheck{
				Present:  true,
				ID:       "queue-7",
				Priority: &priority,
				Waiting:  []domain.QueueWaitingEntry{{ID: "wait-1", Rank: "5", PokemonID: "150"}},
			},
			want: "{\"schemaVersion\":1,\"ok\":true,\"command\":\"queue check\",\"status\":\"present\",\"data\":{\"present\":true,\"id\":\"queue-7\",\"priority\":2,\"waiting\":[{\"id\":\"wait-1\",\"rank\":\"5\",\"pokemonId\":\"150\"}]},\"warnings\":[]}\n",
		},
		{
			check: domain.QueueCheck{Waiting: []domain.QueueWaitingEntry{}},
			want:  "{\"schemaVersion\":1,\"ok\":true,\"command\":\"queue check\",\"status\":\"absent\",\"data\":{\"present\":false,\"waiting\":[]},\"warnings\":[]}\n",
		},
	} {
		operations := &stubRaidOperations{check: testCase.check}
		stdout, err := runPrimitiveCommand(t, operations, "token\n", "--json", "queue", "check", "--pokemon", "150")
		if err != nil {
			t.Fatal(err)
		}
		if stdout != testCase.want || len(operations.calls) != 1 || operations.calls[0].name != "check" {
			t.Fatalf("stdout=%q calls=%#v", stdout, operations.calls)
		}
	}
}

func TestQueueCheckRequiresPokemonBeforeReadingToken(t *testing.T) {
	operations := &stubRaidOperations{}
	command := NewRootCommandWithOptions(RootOptions{Bootstrap: &stubTokenBootstrapper{}, Publisher: &stubTrainerPublisher{}, Operations: operations, TokenFile: "-", RequestTimeout: time.Second})
	command.SetIn(panicReader{})
	command.SetOut(&bytes.Buffer{})
	command.SetErr(&bytes.Buffer{})
	command.SetArgs([]string{"queue", "check"})
	err := command.Execute()
	if output.ExitCodeFor(err) != output.ExitInvalidArguments || len(operations.calls) != 0 {
		t.Fatalf("exit=%d calls=%#v err=%v", output.ExitCodeFor(err), operations.calls, err)
	}
}

func TestQueueCheckSanitizesOperationErrors(t *testing.T) {
	operations := &stubRaidOperations{checkErr: output.NewError(output.CodeReadNetwork, "secret upstream response")}
	stdout, err := runPrimitiveCommand(t, operations, "token\n", "queue", "check", "--pokemon", "150")
	if output.ExitCodeFor(err) != output.ExitReadNetwork || strings.Contains(err.Error(), "secret") || stdout != "" {
		t.Fatalf("exit=%d stdout=%q err=%v", output.ExitCodeFor(err), stdout, err)
	}
	if len(operations.calls) != 1 || operations.calls[0].name != "check" {
		t.Fatalf("calls=%#v", operations.calls)
	}
}

func TestQueueCancelVerifiesAbsenceAndRejectsStillPresent(t *testing.T) {
	for _, testCase := range []struct {
		present bool
		wantErr int
		wantOut string
	}{
		{wantOut: "Kön avbröts.\n"},
		{present: true, wantErr: output.ExitLifecycleConflict},
	} {
		operations := &stubRaidOperations{check: domain.QueueCheck{Present: testCase.present}}
		stdout, err := runPrimitiveCommand(t, operations, "token\n", "queue", "cancel", "--pokemon", "150")
		if output.ExitCodeFor(err) != testCase.wantErr || stdout != testCase.wantOut {
			t.Fatalf("present=%v exit=%d stdout=%q err=%v", testCase.present, output.ExitCodeFor(err), stdout, err)
		}
		if len(operations.calls) != 2 || operations.calls[0].name != "cancel" || operations.calls[1].name != "check" {
			t.Fatalf("calls=%#v", operations.calls)
		}
	}
}

func TestQueueCancelDefaultVerificationPreservesJSONOutput(t *testing.T) {
	operations := &stubRaidOperations{check: domain.QueueCheck{Waiting: []domain.QueueWaitingEntry{}}}
	stdout, err := runPrimitiveCommand(t, operations, "token\n", "--json", "queue", "cancel", "--pokemon", "150")
	if err != nil {
		t.Fatal(err)
	}
	want := "{\"schemaVersion\":1,\"ok\":true,\"command\":\"queue cancel\",\"status\":\"cancelled\",\"data\":{\"cancelled\":true},\"warnings\":[]}\n"
	if stdout != want || len(operations.calls) != 2 || operations.calls[0].name != "cancel" || operations.calls[1].name != "check" {
		t.Fatalf("stdout=%q calls=%#v", stdout, operations.calls)
	}
}

func TestQueueCancelWithoutVerificationNeedsNoPokemonAndCallsCancelOnce(t *testing.T) {
	operations := &stubRaidOperations{}
	stdout, err := runPrimitiveCommand(t, operations, "token\n", "queue", "cancel", "--verify=false")
	if err != nil || stdout != "Avbrytningsbegäran skickades.\n" {
		t.Fatalf("stdout=%q err=%v", stdout, err)
	}
	if len(operations.calls) != 1 || operations.calls[0].name != "cancel" {
		t.Fatalf("calls=%#v", operations.calls)
	}
}

func TestQueueCancelWithoutVerificationRendersRequestedJSON(t *testing.T) {
	operations := &stubRaidOperations{}
	stdout, err := runPrimitiveCommand(t, operations, "token\n", "--json", "queue", "cancel", "--verify=false")
	if err != nil {
		t.Fatal(err)
	}
	want := "{\"schemaVersion\":1,\"ok\":true,\"command\":\"queue cancel\",\"status\":\"requested\",\"data\":{\"requested\":true,\"verified\":false},\"warnings\":[]}\n"
	if stdout != want || len(operations.calls) != 1 || operations.calls[0].name != "cancel" {
		t.Fatalf("stdout=%q calls=%#v", stdout, operations.calls)
	}
}

func TestQueueCancelWithoutVerificationPreservesUnknownWriteOutcome(t *testing.T) {
	operations := &stubRaidOperations{cancelErr: output.NewError(output.CodeWriteOutcomeUnknown, "secret uncertain write")}
	stdout, err := runPrimitiveCommand(t, operations, "token\n", "queue", "cancel", "--verify=false")
	if output.ExitCodeFor(err) != output.ExitWriteOutcomeUnknown || strings.Contains(err.Error(), "secret") || stdout != "" {
		t.Fatalf("exit=%d stdout=%q err=%v", output.ExitCodeFor(err), stdout, err)
	}
	if len(operations.calls) != 1 || operations.calls[0].name != "cancel" {
		t.Fatalf("calls=%#v", operations.calls)
	}
}

func TestLobbiesListUsesFlagsAndIncludesExactIDs(t *testing.T) {
	operations := &stubRaidOperations{raids: []domain.Raid{{ID: "raid-A", Rank: "5", PokemonID: "150"}, {ID: "raid-B", Rank: "mega", PokemonID: "6_x"}}}
	stdout, err := runPrimitiveCommand(t, operations, "token\n", "lobbies", "list", "--page", "2", "--rank", "5", "--host-level", "50", "--exclude-pokemon", "1", "--exclude-pokemon", "2")
	if err != nil || !strings.Contains(stdout, "raid-A rank=5 name=Armored Mewtwo pokemon=150") || !strings.Contains(stdout, "raid-B rank=mega name=Mega Charizard X pokemon=6_x") {
		t.Fatalf("stdout=%q err=%v", stdout, err)
	}
	call := operations.calls[0]
	if call.name != "list" || call.query.Page != 2 || call.query.SearchRank != "5" || call.query.HostLevel != 50 || len(call.query.Filters) != 2 {
		t.Fatalf("call=%+v", call)
	}
}

func TestLobbiesListMapsMinimumHostRating(t *testing.T) {
	for _, testCase := range []struct {
		minimum int
		want    []int
	}{
		{minimum: -1, want: []int{}},
		{minimum: 0, want: []int{-1}},
		{minimum: 3, want: []int{-1, 0, 1, 2}},
		{minimum: 5, want: []int{-1, 0, 1, 2, 3, 4}},
	} {
		t.Run(fmt.Sprint(testCase.minimum), func(t *testing.T) {
			operations := &stubRaidOperations{}
			_, err := runPrimitiveCommand(t, operations, "token\n", "lobbies", "list", "--min-host-rating", fmt.Sprint(testCase.minimum))
			if err != nil || len(operations.calls) != 1 {
				t.Fatalf("err=%v calls=%#v", err, operations.calls)
			}
			if got := operations.calls[0].query.HostEvaluate; !reflect.DeepEqual(got, testCase.want) {
				t.Fatalf("host evaluate=%v want=%v", got, testCase.want)
			}
		})
	}
}

func TestLobbiesListRejectsInvalidMinimumHostRatingBeforeTokenOrNetwork(t *testing.T) {
	for _, minimum := range []string{"-2", "6"} {
		operations := &stubRaidOperations{}
		command := NewRootCommandWithOptions(RootOptions{Bootstrap: &stubTokenBootstrapper{}, Publisher: &stubTrainerPublisher{}, Operations: operations, TokenFile: "-", RequestTimeout: time.Second})
		command.SetIn(panicReader{})
		command.SetOut(&bytes.Buffer{})
		command.SetErr(&bytes.Buffer{})
		command.SetArgs([]string{"lobbies", "list", "--min-host-rating", minimum})
		err := command.Execute()
		if output.ExitCodeFor(err) != output.ExitInvalidArguments || len(operations.calls) != 0 {
			t.Fatalf("minimum=%s exit=%d calls=%#v err=%v", minimum, output.ExitCodeFor(err), operations.calls, err)
		}
	}
}

func TestLobbiesListCanSkipMetadata(t *testing.T) {
	raid := domain.Raid{ID: "raid-A", Rank: "5", PokemonID: "150", HostTrainerCode: "123456789012", Deleted: true, IsMe: true, MinimumGuestLevel: 40}
	operations := &stubRaidOperations{raids: []domain.Raid{raid}}
	fetcher := &stubMetadataFetcher{panic: true}
	stdout, err := runPrimitiveCommandWithMetadata(t, operations, fetcher, "token\n", "--json", "lobbies", "list", "--include-metadata=false")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"deleted":true`, `"isMe":true`, `"minimumGuestLevel":40`} {
		if !strings.Contains(stdout, want) {
			t.Fatalf("stdout=%q missing %s", stdout, want)
		}
	}
	if strings.Contains(stdout, "pokemonName") || strings.Contains(stdout, "123456789012") || strings.Contains(stdout, "hostTrainerCode") || fetcher.calls != 0 {
		t.Fatalf("stdout=%q metadata calls=%d", stdout, fetcher.calls)
	}

	stdout, err = runPrimitiveCommandWithMetadata(t, operations, fetcher, "token\n", "lobbies", "list", "--include-metadata=false")
	if err != nil || stdout != "raid-A rank=5 pokemon=150 players=0/0\n" || fetcher.calls != 0 {
		t.Fatalf("stdout=%q err=%v metadata calls=%d", stdout, err, fetcher.calls)
	}
}

func TestLobbiesListAcceptsEmptyJSONList(t *testing.T) {
	stdout, err := runPrimitiveCommand(t, &stubRaidOperations{}, "token\n", "--json", "lobbies", "list")
	if err != nil {
		t.Fatal(err)
	}
	want := "{\"schemaVersion\":1,\"ok\":true,\"command\":\"lobbies list\",\"status\":\"listed\",\"data\":[],\"warnings\":[]}\n"
	if stdout != want {
		t.Fatalf("stdout=%q want=%q", stdout, want)
	}
}

func TestHostCreateExposesSemanticOptionsOnly(t *testing.T) {
	root := NewRootCommandWithOptions(RootOptions{Bootstrap: &stubTokenBootstrapper{}, Publisher: &stubTrainerPublisher{}, Operations: &stubRaidOperations{}, Metadata: &stubMetadataFetcher{catalog: testCatalog(t)}, TokenFile: "-", RequestTimeout: time.Second})
	command, _, err := root.Find([]string{"host", "create"})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"regional-raid", "rank", "color", "weather", "guest-party-color", "guest-score", "weather-boost", "exclude-pokemon", "possible"} {
		if flag := command.Flags().Lookup(name); flag != nil {
			t.Fatalf("unsupported raw flag exposed: %s", flag.Name)
		}
	}
	for _, name := range []string{"pokemon", "current-weather", "gym-color", "pass-type", "weather-boosted", "guest-level", "guest-rating"} {
		if flag := command.Flags().Lookup(name); flag == nil {
			t.Fatalf("semantic flag missing: %s", name)
		}
	}
}

func TestHostCreateDerivesCatalogFieldsAndMapsSemanticOptions(t *testing.T) {
	operations := &stubRaidOperations{found: &domain.Raid{ID: "44544920"}}
	fetcher := &stubMetadataFetcher{catalog: testCatalog(t)}
	stdout, err := runPrimitiveCommandWithMetadata(t, operations, fetcher, "opaque-token\n", "--json", "host", "create",
		"--start-date", "2026/11/27 16:23:35", "--pokemon", "ピカチュウ(太陽の冠)",
		"--trainer-name", "Babbssan", "--trainer-level", "59", "--trainer-country", "world",
		"--trainer-code-file", protectedTrainerCodeFile(t, "172056762594"), "--span", "45", "--current-weather", "cloudy",
		"--gym-color", "mystic", "--pass-type", "remote", "--guest-level", "5",
		"--guest-rating", "0", "--hot")
	if err != nil {
		t.Fatal(err)
	}
	want := "{\"schemaVersion\":1,\"ok\":true,\"command\":\"host create\",\"status\":\"created\",\"data\":{\"created\":true,\"raidId\":\"44544920\"},\"warnings\":[]}\n"
	if stdout != want || len(operations.calls) != 1 || fetcher.calls != 1 {
		t.Fatalf("stdout=%q calls=%#v metadata=%d", stdout, operations.calls, fetcher.calls)
	}
	call := operations.calls[0]
	if call.name != "host-create" || call.token != "opaque-token" || call.trainer.CodeFormValue() != "172056762594" || call.options.Timeout != 3*time.Second {
		t.Fatalf("call=%+v", call)
	}
	input := call.hostInput
	if input.StartDate != "2026/11/27 16:23:35" || input.Rank != "1" || input.PokemonID != "ピカチュウ(太陽の冠)" || input.Span != 45 || input.CurrentWeather != 5 || input.MaxUsers != 5 || input.GymColor != 2 || input.PassType != 0 || input.GuestLevel != 0 || input.GuestScore != -1 || !input.Hot || !reflect.DeepEqual(input.WeatherBoosts, []string{"rain"}) {
		t.Fatalf("host input=%+v", input)
	}
}

func TestHostSemanticMappingsMatchRaidNowWireValues(t *testing.T) {
	weather := map[string]int{"unknown": 0, "sunny": 1, "clear-night": 2, "partly-cloudy": 3, "partly-cloudy-night": 4, "cloudy": 5, "rain": 6, "snow": 7, "windy": 8, "fog": 9}
	for name, want := range weather {
		if got, ok := hostCurrentWeather(name); !ok || got != want {
			t.Fatalf("weather %q=(%d,%t), want (%d,true)", name, got, ok, want)
		}
	}
	gym := map[string]int{"neutral": 0, "valor": 1, "mystic": 2, "instinct": 3}
	for name, want := range gym {
		if got, ok := hostGymColor(name); !ok || got != want {
			t.Fatalf("gym %q=(%d,%t), want (%d,true)", name, got, ok, want)
		}
	}
	passes := map[string]int{"remote": 0, "local": 1}
	for name, want := range passes {
		if got, ok := hostPassType(name); !ok || got != want {
			t.Fatalf("pass %q=(%d,%t), want (%d,true)", name, got, ok, want)
		}
	}
	levels := map[int]int{5: 0, 40: 40, 50: 50, 60: 60, 70: 70}
	for name, want := range levels {
		if got, ok := hostGuestLevel(name); !ok || got != want {
			t.Fatalf("level %d=(%d,%t), want (%d,true)", name, got, ok, want)
		}
	}
	ratings := map[string]int{"all": 0, "0": -1, "1": 1, "2": 2, "3": 3, "4": 4, "5": 5}
	for name, want := range ratings {
		if got, ok := hostGuestRating(name); !ok || got != want {
			t.Fatalf("rating %q=(%d,%t), want (%d,true)", name, got, ok, want)
		}
	}
}

func TestHostCreateRejectsInvalidSemanticOptionsBeforeMetadataOrSecrets(t *testing.T) {
	for _, args := range [][]string{
		{"--current-weather", "storm"},
		{"--gym-color", "purple"},
		{"--pass-type", "teleport"},
		{"--guest-level", "41"},
		{"--guest-rating", "6"},
		{"--pass-type", "remote", "--max-users", "10"},
	} {
		operations := &stubRaidOperations{}
		fetcher := &stubMetadataFetcher{panic: true}
		command := NewRootCommandWithOptions(RootOptions{Bootstrap: &stubTokenBootstrapper{}, Publisher: &stubTrainerPublisher{}, Operations: operations, Metadata: fetcher, TokenFile: "-", RequestTimeout: time.Second})
		command.SetIn(panicReader{})
		command.SetOut(&bytes.Buffer{})
		command.SetErr(&bytes.Buffer{})
		base := []string{"host", "create", "--start-date", "2026/11/27 16:23:35", "--pokemon", "25", "--trainer-name", "Ash123", "--trainer-level", "50", "--trainer-country", "se", "--trainer-code-file", protectedTrainerCodeFile(t, "123456789012")}
		command.SetArgs(append(base, args...))
		err := command.Execute()
		if output.ExitCodeFor(err) != output.ExitInvalidArguments || len(operations.calls) != 0 || fetcher.calls != 0 {
			t.Fatalf("args=%v exit=%d calls=%#v metadata=%d err=%v", args, output.ExitCodeFor(err), operations.calls, fetcher.calls, err)
		}
	}
}

func TestHostCreateReturnsMetadataUnavailableForMissingOrUnavailablePokemon(t *testing.T) {
	for _, pokemon := range []string{"missing", "rankless", "stale", "no-weather"} {
		catalog, err := metadata.Parse([]byte(`<script>const aryPokemon={"rankless":{"en":"Rankless"},"stale":{"en":"Stale","poke_raid_rank":"1","weather":["rain"]},"no-weather":{"en":"No weather","poke_raid_rank":"1"}}; const aryPokeRaid={"1":["no-weather"]};</script>`))
		if err != nil {
			t.Fatal(err)
		}
		operations := &stubRaidOperations{}
		fetcher := &stubMetadataFetcher{catalog: catalog}
		stdout, err := runPrimitiveCommandWithMetadata(t, operations, fetcher, "token\n", "host", "create", "--start-date", "2026/11/27 16:23:35", "--pokemon", pokemon, "--trainer-name", "Ash123", "--trainer-level", "50", "--trainer-country", "se", "--trainer-code-file", protectedTrainerCodeFile(t, "123456789012"))
		if output.ExitCodeFor(err) != output.ExitMetadataUnavailable || stdout != "" || len(operations.calls) != 0 || fetcher.calls != 1 {
			t.Fatalf("pokemon=%s exit=%d stdout=%q calls=%#v metadata=%d err=%v", pokemon, output.ExitCodeFor(err), stdout, operations.calls, fetcher.calls, err)
		}
	}
}

func TestHostStatusUsesChildListAndRendersPlayers(t *testing.T) {
	players := domain.RaidPlayers{Players: []domain.RaidPlayer{{ID: "176894134", TrainerName: "Guest7", Level: 50}}, Count: 1}
	operations := &stubRaidOperations{players: players}
	stdout, err := runPrimitiveCommand(t, operations, "token\n", "--json", "host", "status", "--raid-id", "44544920")
	if err != nil || !strings.Contains(stdout, `"command":"host status"`) || !strings.Contains(stdout, `"id":"176894134"`) {
		t.Fatalf("stdout=%q err=%v", stdout, err)
	}
	if len(operations.calls) != 1 || operations.calls[0].name != "players" || operations.calls[0].raidID != "44544920" {
		t.Fatalf("calls=%#v", operations.calls)
	}

	operations = &stubRaidOperations{players: players}
	stdout, err = runPrimitiveCommand(t, operations, "token\n", "host", "status", "--raid-id", "44544920")
	if err != nil || stdout != "players=1 ready=0 deleted=false\nguest-id=176894134 Guest7 level=50 country= rating=none ready=false\n" {
		t.Fatalf("human stdout=%q err=%v", stdout, err)
	}
}

func TestHostLifecycleCommandsCallExactPrimitiveOnce(t *testing.T) {
	tests := []struct {
		name string
		args []string
		call string
		want string
	}{
		{name: "close", args: []string{"host", "close", "--raid-id", "44544920"}, call: "host-close", want: "Lobbyn stängdes.\n"},
		{name: "start", args: []string{"host", "start", "--raid-id", "44544920"}, call: "host-start", want: "Raidstart markerad.\n"},
		{name: "kick", args: []string{"host", "kick", "--raid-id", "44544920", "--guest-id", "176894134"}, call: "host-kick", want: "Gästen kickades.\n"},
	}
	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			operations := &stubRaidOperations{}
			stdout, err := runPrimitiveCommand(t, operations, "token\n", testCase.args...)
			if err != nil || stdout != testCase.want || len(operations.calls) != 1 || operations.calls[0].name != testCase.call {
				t.Fatalf("stdout=%q err=%v calls=%#v", stdout, err, operations.calls)
			}
			if testCase.name == "kick" && operations.calls[0].guestID != "176894134" {
				t.Fatalf("call=%+v", operations.calls[0])
			}
		})
	}
}

func TestRaidJoinNeedsNoTrainerCodeAndRendersJSON(t *testing.T) {
	operations := &stubRaidOperations{}
	stdout, err := runPrimitiveCommand(t, operations, "token\n", "--json", "raid", "join", "--raid-id", "raid-9", "--trainer-name", "Misty7", "--trainer-level", "44", "--trainer-country", "JP")
	if err != nil {
		t.Fatal(err)
	}
	want := "{\"schemaVersion\":1,\"ok\":true,\"command\":\"raid join\",\"status\":\"joined\",\"data\":{\"joined\":true,\"raidId\":\"raid-9\"},\"warnings\":[]}\n"
	if stdout != want || len(operations.calls) != 1 || operations.calls[0].identity.CountryFormValue() != "jp" {
		t.Fatalf("stdout=%q calls=%#v", stdout, operations.calls)
	}
}

func TestRaidJoinRendersExactHumanSuccess(t *testing.T) {
	stdout, err := runPrimitiveCommand(t, &stubRaidOperations{}, "token\n", "raid", "join", "--raid-id", "raid-9", "--trainer-name", "Misty7", "--trainer-level", "44", "--trainer-country", "JP")
	if err != nil || stdout != "Anslutningen skickades.\n" {
		t.Fatalf("stdout=%q err=%v", stdout, err)
	}
}

func TestRaidReadyCallsOnceAndRendersStableJSON(t *testing.T) {
	operations := &stubRaidOperations{}
	tokenFile := protectedTrainerCodeFile(t, "opaque-token\n")
	stdout, err := runPrimitiveCommand(t, operations, "", "--json", "--token-file", tokenFile, "raid", "ready", "--raid-id", "raid-9")
	if err != nil {
		t.Fatal(err)
	}
	want := "{\"schemaVersion\":1,\"ok\":true,\"command\":\"raid ready\",\"status\":\"ready\",\"data\":{\"ready\":true,\"raidId\":\"raid-9\"},\"warnings\":[]}\n"
	if stdout != want || len(operations.calls) != 1 {
		t.Fatalf("stdout=%q calls=%#v", stdout, operations.calls)
	}
	call := operations.calls[0]
	if call.name != "ready" || call.token != "opaque-token" || call.raidID != "raid-9" || call.options.Timeout != 3*time.Second {
		t.Fatalf("call=%+v", call)
	}
}

func TestRaidReadyRejectsMissingRaidIDBeforeReadingToken(t *testing.T) {
	operations := &stubRaidOperations{}
	command := NewRootCommandWithOptions(RootOptions{Bootstrap: &stubTokenBootstrapper{}, Publisher: &stubTrainerPublisher{}, Operations: operations, TokenFile: "-", RequestTimeout: time.Second})
	command.SetIn(panicReader{})
	command.SetOut(&bytes.Buffer{})
	command.SetErr(&bytes.Buffer{})
	command.SetArgs([]string{"raid", "ready"})
	err := command.Execute()
	if output.ExitCodeFor(err) != output.ExitInvalidArguments || len(operations.calls) != 0 {
		t.Fatalf("exit=%d calls=%#v err=%v", output.ExitCodeFor(err), operations.calls, err)
	}
}

func TestRaidReadyRejectsInvalidRaidIDWithoutNetwork(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { requests.Add(1) }))
	defer server.Close()
	client, err := upstream.NewClient(upstream.Config{Endpoint: server.URL, HTTPClient: server.Client(), AllowInsecureHTTP: true})
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := runPrimitiveCommand(t, client, "token\n", "raid", "ready", "--raid-id", "\n")
	if output.ExitCodeFor(err) != output.ExitInvalidArguments || stdout != "" || requests.Load() != 0 {
		t.Fatalf("exit=%d stdout=%q requests=%d err=%v", output.ExitCodeFor(err), stdout, requests.Load(), err)
	}
}

func TestRaidReadyPreservesSanitizedRejectionText(t *testing.T) {
	operations := &stubRaidOperations{err: output.NewError(output.CodeUpstreamRejection, "Upstream avvisade begäran: Lobby is full.")}
	stdout, err := runPrimitiveCommand(t, operations, "token\n", "raid", "ready", "--raid-id", "raid-9")
	if output.ExitCodeFor(err) != output.ExitUpstreamRejection || err.Error() != "Upstream avvisade begäran: Lobby is full." || stdout != "" {
		t.Fatalf("exit=%d stdout=%q err=%v", output.ExitCodeFor(err), stdout, err)
	}
	if len(operations.calls) != 1 || operations.calls[0].name != "ready" {
		t.Fatalf("calls=%#v", operations.calls)
	}
}

func TestRaidReadyPreservesUnknownWriteOutcomeWithoutRetry(t *testing.T) {
	operations := &stubRaidOperations{err: output.NewError(output.CodeWriteOutcomeUnknown, "secret uncertain write")}
	stdout, err := runPrimitiveCommand(t, operations, "token\n", "raid", "ready", "--raid-id", "raid-9")
	if output.ExitCodeFor(err) != output.ExitWriteOutcomeUnknown || strings.Contains(err.Error(), "secret") || stdout != "" {
		t.Fatalf("exit=%d stdout=%q err=%v", output.ExitCodeFor(err), stdout, err)
	}
	if len(operations.calls) != 1 || operations.calls[0].name != "ready" {
		t.Fatalf("calls=%#v", operations.calls)
	}
}

func TestRaidPlayersCallsListOnceAndRendersUnchangedJSON(t *testing.T) {
	rating := 5
	players := domain.RaidPlayers{Players: []domain.RaidPlayer{{ID: "hidden-player-id", TrainerName: "Ash123", Level: 50, Country: "se", Rating: &rating, Ready: true, IsMe: true}}, Count: 1, ReadyCount: 1, RaidDeleted: false}
	operations := &stubRaidOperations{players: players}
	fetcher := &stubMetadataFetcher{panic: true}
	stdout, err := runPrimitiveCommandWithMetadata(t, operations, fetcher, "token\n", "--json", "raid", "players", "--raid-id", "raid-9")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"command":"raid players"`, `"status":"listed"`, `"data":{"players":[{"id":"hidden-player-id"`, `"count":1`, `"readyCount":1`, `"raidDeleted":false`} {
		if !strings.Contains(stdout, want) {
			t.Fatalf("stdout=%q missing %s", stdout, want)
		}
	}
	if len(operations.calls) != 1 || operations.calls[0].name != "players" || operations.calls[0].raidID != "raid-9" || operations.calls[0].options.Timeout != 3*time.Second || fetcher.calls != 0 {
		t.Fatalf("calls=%#v metadata calls=%d", operations.calls, fetcher.calls)
	}
}

func TestRaidPlayersHumanOmitsHiddenIDsAndRendersRows(t *testing.T) {
	rating := 5
	players := domain.RaidPlayers{Players: []domain.RaidPlayer{
		{ID: "hidden-player-id", TrainerName: "Ash123", Level: 50, Country: "se", Rating: &rating, Ready: true, IsMe: true},
		{ID: "another-hidden-id", TrainerName: "Misty7", Level: 44},
	}, Count: 2, ReadyCount: 1}
	stdout, err := runPrimitiveCommand(t, &stubRaidOperations{players: players}, "token\n", "raid", "players", "--raid-id", "raid-9")
	want := "players=2 ready=1 deleted=false\nAsh123 level=50 country=se rating=5 ready=true me=true\nMisty7 level=44 country= rating=none ready=false me=false\n"
	if err != nil || stdout != want || strings.Contains(stdout, "hidden") {
		t.Fatalf("stdout=%q err=%v", stdout, err)
	}
}

func TestRaidGetCallsFindOnceWithoutMetadataOrPlayers(t *testing.T) {
	raid := &domain.Raid{ID: "raid-9", Rank: "5", PokemonID: "150", Count: 2}
	operations := &stubRaidOperations{found: raid}
	fetcher := &stubMetadataFetcher{panic: true}
	stdout, err := runPrimitiveCommandWithMetadata(t, operations, fetcher, "token\n", "raid", "get", "--raid-id", "raid-9")
	if err != nil || stdout != "raid-9 pokemon=150 players=2\n" {
		t.Fatalf("stdout=%q err=%v", stdout, err)
	}
	if len(operations.calls) != 1 || operations.calls[0].name != "find" || operations.calls[0].options.Timeout != 3*time.Second || fetcher.calls != 0 {
		t.Fatalf("calls=%#v metadata calls=%d", operations.calls, fetcher.calls)
	}
}

func TestRaidGetReturnsNotFoundForValidAbsence(t *testing.T) {
	operations := &stubRaidOperations{}
	stdout, err := runPrimitiveCommand(t, operations, "token\n", "raid", "get", "--raid-id", "missing")
	if output.ExitCodeFor(err) != output.ExitNotFound || stdout != "" || len(operations.calls) != 1 || operations.calls[0].name != "find" {
		t.Fatalf("exit=%d stdout=%q calls=%#v err=%v", output.ExitCodeFor(err), stdout, operations.calls, err)
	}
}

func TestRaidGetJSONIncludesEndTimeAndMarksHostTrainerCode(t *testing.T) {
	raid := &domain.Raid{ID: "raid-9", Rank: "5", PokemonID: "150", Count: 2, EndsAt: "2026-12-02T15:19:04Z", HostTrainerCode: "123456789012"}
	operations := &stubRaidOperations{found: raid}
	stdout, err := runPrimitiveCommand(t, operations, "token\n", "--json", "raid", "get", "--raid-id", "raid-9")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"command":"raid get"`, `"status":"found"`, `"endsAt":"2026-12-02T15:19:04Z"`, `"hostTrainerCode":"123456789012"`, `"containsSecret":true`, `"warnings":["Värdens tränarkod är hemlig; hantera den säkert."]`} {
		if !strings.Contains(stdout, want) {
			t.Fatalf("stdout=%q missing %s", stdout, want)
		}
	}
	if len(operations.calls) != 1 || operations.calls[0].name != "find" {
		t.Fatalf("calls=%#v", operations.calls)
	}
}

func TestRaidGetJSONWithoutCodeHasNoSecretWarning(t *testing.T) {
	raid := &domain.Raid{ID: "raid-9", PokemonID: "150"}
	stdout, err := runPrimitiveCommand(t, &stubRaidOperations{found: raid}, "token\n", "--json", "raid", "get", "--raid-id", "raid-9")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stdout, `"containsSecret":false`) || !strings.Contains(stdout, `"warnings":[]`) || strings.Contains(stdout, "hostTrainerCode") {
		t.Fatalf("stdout=%q", stdout)
	}
}

func TestRaidGetHumanNeverPrintsHostTrainerCode(t *testing.T) {
	raid := &domain.Raid{ID: "raid-9", PokemonID: "150", Count: 2, HostTrainerCode: "123456789012"}
	stdout, err := runPrimitiveCommand(t, &stubRaidOperations{found: raid}, "token\n", "raid", "get", "--raid-id", "raid-9")
	if err != nil || stdout != "raid-9 pokemon=150 players=2\n" || strings.Contains(stdout, raid.HostTrainerCode) {
		t.Fatalf("stdout=%q err=%v", stdout, err)
	}
}

func TestRaidStatusFindsRaidThenListsPlayers(t *testing.T) {
	raid := &domain.Raid{ID: "raid-9", PokemonID: "150", Count: 2}
	operations := &stubRaidOperations{found: raid, players: domain.RaidPlayers{Count: 2, ReadyCount: 1, Players: []domain.RaidPlayer{{ID: "p1", TrainerName: "Ash123"}}}}
	stdout, err := runPrimitiveCommand(t, operations, "token\n", "--json", "raid", "status", "--raid-id", "raid-9")
	if err != nil || !strings.Contains(stdout, `"raid":{"id":"raid-9"`) || !strings.Contains(stdout, `"pokemonName":"Armored Mewtwo"`) || !strings.Contains(stdout, `"players":{"players":[`) {
		t.Fatalf("stdout=%q err=%v", stdout, err)
	}
	if len(operations.calls) != 2 || operations.calls[0].name != "find" || operations.calls[1].name != "players" {
		t.Fatalf("calls=%#v", operations.calls)
	}

	operations = &stubRaidOperations{}
	_, err = runPrimitiveCommand(t, operations, "token\n", "raid", "status", "--raid-id", "missing")
	if output.ExitCodeFor(err) != output.ExitNotFound || len(operations.calls) != 1 {
		t.Fatalf("exit=%d calls=%#v", output.ExitCodeFor(err), operations.calls)
	}
}

func TestRaidStatusJSONIncludesMarkedHostTrainerCodeButHumanDoesNot(t *testing.T) {
	raid := &domain.Raid{ID: "raid-9", PokemonID: "150", HostTrainerCode: "123456789012"}
	players := domain.RaidPlayers{Count: 2, ReadyCount: 1}
	operations := &stubRaidOperations{found: raid, players: players}
	stdout, err := runPrimitiveCommand(t, operations, "token\n", "--json", "raid", "status", "--raid-id", "raid-9")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"hostTrainerCode":"123456789012"`, `"containsSecret":true`, `"warnings":["Värdens tränarkod är hemlig; hantera den säkert."]`} {
		if !strings.Contains(stdout, want) {
			t.Fatalf("stdout=%q missing %s", stdout, want)
		}
	}

	operations = &stubRaidOperations{found: raid, players: players}
	stdout, err = runPrimitiveCommand(t, operations, "token\n", "raid", "status", "--raid-id", "raid-9")
	if err != nil || strings.Contains(stdout, raid.HostTrainerCode) {
		t.Fatalf("stdout=%q err=%v", stdout, err)
	}
}

func TestRaidLeaveWithoutVerificationCallsLeaveOnce(t *testing.T) {
	operations := &stubRaidOperations{}
	stdout, err := runPrimitiveCommand(t, operations, "token\n", "raid", "leave", "--raid-id", "raid-9", "--verify=false")
	if err != nil || stdout != "Begäran att lämna raiden skickades.\n" {
		t.Fatalf("stdout=%q err=%v", stdout, err)
	}
	if len(operations.calls) != 1 || operations.calls[0].name != "leave" {
		t.Fatalf("calls=%#v", operations.calls)
	}
}

func TestRaidLeaveWithoutVerificationRendersRequestedJSON(t *testing.T) {
	operations := &stubRaidOperations{}
	stdout, err := runPrimitiveCommand(t, operations, "token\n", "--json", "raid", "leave", "--raid-id", "raid-9", "--verify=false")
	if err != nil {
		t.Fatal(err)
	}
	want := "{\"schemaVersion\":1,\"ok\":true,\"command\":\"raid leave\",\"status\":\"requested\",\"data\":{\"requested\":true,\"verified\":false,\"raidId\":\"raid-9\"},\"warnings\":[]}\n"
	if stdout != want || len(operations.calls) != 1 || operations.calls[0].name != "leave" {
		t.Fatalf("stdout=%q calls=%#v", stdout, operations.calls)
	}
}

func TestRaidLeaveWithoutVerificationPreservesUnknownWriteOutcome(t *testing.T) {
	operations := &stubRaidOperations{err: output.NewError(output.CodeWriteOutcomeUnknown, "secret uncertain write")}
	stdout, err := runPrimitiveCommand(t, operations, "token\n", "raid", "leave", "--raid-id", "raid-9", "--verify=false")
	if output.ExitCodeFor(err) != output.ExitWriteOutcomeUnknown || strings.Contains(err.Error(), "secret") || stdout != "" {
		t.Fatalf("exit=%d stdout=%q err=%v", output.ExitCodeFor(err), stdout, err)
	}
	if len(operations.calls) != 1 || operations.calls[0].name != "leave" {
		t.Fatalf("calls=%#v", operations.calls)
	}
}

func TestRaidLeaveDefaultVerificationPreservesJSONOutput(t *testing.T) {
	operations := &stubRaidOperations{}
	stdout, err := runPrimitiveCommand(t, operations, "token\n", "--json", "raid", "leave", "--raid-id", "raid-9")
	if err != nil {
		t.Fatal(err)
	}
	want := "{\"schemaVersion\":1,\"ok\":true,\"command\":\"raid leave\",\"status\":\"left\",\"data\":{\"left\":true,\"raidId\":\"raid-9\"},\"warnings\":[]}\n"
	if stdout != want || len(operations.calls) != 2 || operations.calls[0].name != "leave" || operations.calls[1].name != "find" {
		t.Fatalf("stdout=%q calls=%#v", stdout, operations.calls)
	}
}

func TestRaidLeaveVerifiesAbsenceAndDoesNotVerifyUncertainWrite(t *testing.T) {
	operations := &stubRaidOperations{}
	stdout, err := runPrimitiveCommand(t, operations, "token\n", "raid", "leave", "--raid-id", "raid-9")
	if err != nil || stdout != "Raiden lämnades.\n" || len(operations.calls) != 2 || operations.calls[0].name != "leave" || operations.calls[1].name != "find" {
		t.Fatalf("stdout=%q err=%v calls=%#v", stdout, err, operations.calls)
	}

	operations = &stubRaidOperations{err: output.NewError(output.CodeWriteOutcomeUnknown, "secret")}
	_, err = runPrimitiveCommand(t, operations, "token\n", "raid", "leave", "--raid-id", "raid-9")
	if output.ExitCodeFor(err) != output.ExitWriteOutcomeUnknown || len(operations.calls) != 1 || operations.calls[0].name != "leave" {
		t.Fatalf("exit=%d calls=%#v", output.ExitCodeFor(err), operations.calls)
	}

	raid := &domain.Raid{ID: "raid-9"}
	operations = &stubRaidOperations{found: raid}
	_, err = runPrimitiveCommand(t, operations, "token\n", "raid", "leave", "--raid-id", "raid-9")
	if output.ExitCodeFor(err) != output.ExitLifecycleConflict || len(operations.calls) != 2 {
		t.Fatalf("exit=%d calls=%#v", output.ExitCodeFor(err), operations.calls)
	}
}

func TestPrimitiveCommandsValidateBeforeCallingOperations(t *testing.T) {
	for _, args := range [][]string{
		{"queue", "status", "--rank", "5"},
		{"queue", "check"},
		{"queue", "cancel"},
		{"lobbies", "list", "--page", "0"},
		{"lobbies", "list", "--host-level", "41"},
		{"raid", "join", "--raid-id", "raid", "--trainer-name", "A!", "--trainer-level", "50", "--trainer-country", "se"},
		{"raid", "get"},
		{"raid", "players"},
		{"raid", "status"},
		{"raid", "ready"},
		{"raid", "leave"},
	} {
		operations := &stubRaidOperations{}
		_, err := runPrimitiveCommand(t, operations, "token\n", args...)
		if output.ExitCodeFor(err) == output.ExitSuccess || len(operations.calls) != 0 {
			t.Fatalf("args=%v exit=%d calls=%#v", args, output.ExitCodeFor(err), operations.calls)
		}
	}
}
