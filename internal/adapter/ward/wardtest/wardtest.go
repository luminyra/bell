// Package wardtest is a fake of ward's gRPC UserService and AccessService for
// tests: it serves the users, push targets and organizations set for each app to callers with the app's
// secret key, and records the tokens unregistered.
package wardtest

import (
	"context"
	"maps"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	accessv1 "github.com/luminyra/ward/api/gen/go/ward/access/v1"
	userv1 "github.com/luminyra/ward/api/gen/go/ward/user/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

// User is a user that the fake serves. Only verified addresses are given
// out.
type User struct {
	Email, Phone                 string
	EmailVerified, PhoneVerified bool
	Disabled                     bool
	// OpenIDs are the user's openids by the AppID of a WeChat app.
	OpenIDs map[string]string
	// Roles are the user's in the app.
	Roles []string
}

// Member is a member of an organization that the fake serves.
type Member struct {
	UserID string
	Roles  []string
}

// Target is a push target that the fake serves.
type Target struct {
	SessionID, Provider, Token, Environment string
}

// Server serves ward's UserService and AccessService on a local address.
type Server struct {
	userv1.UnimplementedUserServiceServer
	accessv1.UnimplementedAccessServiceServer
	// Addr is the address to dial.
	Addr string

	keys map[string]string // secret key -> app

	mu           sync.Mutex
	users        map[string]User     // "<app>/<user>"
	targets      map[string][]Target // "<app>/<user>"
	members      map[string][]Member // "<app>/<organization>"
	unregistered []string
	broken       bool
	revoked      map[string]bool // by secret key
	gone         map[string]bool // by app
}

// DeleteApp has Gone report app from now on.
func (s *Server) DeleteApp(app string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.gone == nil {
		s.gone = map[string]bool{}
	}
	s.gone[app] = true
}

// Gone reports whether DeleteApp deleted app.
func (s *Server) Gone(app string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.gone[app]
}

// Start serves until the test ends, to callers with keys, by secret key the
// app each one is of.
func Start(t testing.TB, keys map[string]string) *Server {
	t.Helper()
	lis, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{Addr: lis.Addr().String(), keys: keys, users: map[string]User{}, targets: map[string][]Target{}, members: map[string][]Member{}}
	g := grpc.NewServer()
	userv1.RegisterUserServiceServer(g, s)
	accessv1.RegisterAccessServiceServer(g, s)
	go func() { _ = g.Serve(lis) }()
	t.Cleanup(g.Stop)
	return s
}

// SetUser sets a user of app; one never set is not found.
func (s *Server) SetUser(app, user string, u User) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.users[app+"/"+user] = u
}

// SetTargets sets the push targets of a user of app.
func (s *Server) SetTargets(app, user string, targets ...Target) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.targets[app+"/"+user] = targets
}

// SetOrganization sets the members of an organization of app; one never set
// is not found.
func (s *Server) SetOrganization(app, organization string, members ...Member) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.members[app+"/"+organization] = members
}

// Break makes every call fail as unavailable, or work again.
func (s *Server) Break(broken bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.broken = broken
}

// Revoke has key refused from now on, or taken again.
func (s *Server) Revoke(key string, revoked bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.revoked == nil {
		s.revoked = map[string]bool{}
	}
	s.revoked[key] = revoked
}

// Revoked reports whether key is refused.
func (s *Server) Revoked(key string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.revoked[key]
}

// Unregistered returns the tokens unregistered, as "<app>/<provider>:<token>".
func (s *Server) Unregistered() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.unregistered)
}

func (s *Server) app(ctx context.Context) (string, error) {
	if s.broken {
		return "", status.Error(codes.Unavailable, "ward is down")
	}
	md, _ := metadata.FromIncomingContext(ctx)
	for _, v := range md.Get("authorization") {
		for key, app := range s.keys {
			if v == "Bearer "+key && !s.revoked[key] {
				return app, nil
			}
		}
	}
	return "", status.Error(codes.Unauthenticated, "no secret key")
}

// GetUser serves a user.
func (s *Server) GetUser(ctx context.Context, r *userv1.GetUserRequest) (*userv1.User, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	app, err := s.app(ctx)
	if err != nil {
		return nil, err
	}
	u, ok := s.users[app+"/"+r.GetUserId()]
	if !ok {
		return nil, status.Error(codes.NotFound, "no such user")
	}
	return &userv1.User{
		UserId: r.GetUserId(), Email: u.Email, EmailVerified: u.EmailVerified,
		Phone: u.Phone, PhoneVerified: u.PhoneVerified, Disabled: u.Disabled,
	}, nil
}

// ListUserIdentities serves the WeChat identity of a user with openids.
func (s *Server) ListUserIdentities(ctx context.Context, r *userv1.ListUserIdentitiesRequest) (*userv1.ListUserIdentitiesResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	app, err := s.app(ctx)
	if err != nil {
		return nil, err
	}
	u, ok := s.users[app+"/"+r.GetUserId()]
	if !ok {
		return nil, status.Error(codes.NotFound, "no such user")
	}
	out := &userv1.ListUserIdentitiesResponse{Identities: []*userv1.UserIdentity{{Provider: "google", Issuer: "https://accounts.google.com"}}}
	if len(u.OpenIDs) > 0 {
		out.Identities = append(out.Identities, &userv1.UserIdentity{Provider: "wechat", Issuer: "https://open.weixin.qq.com", OpenIds: u.OpenIDs})
	}
	return out, nil
}

// ListMembers serves an organization's members, two to a page.
func (s *Server) ListMembers(ctx context.Context, r *accessv1.ListMembersRequest) (*accessv1.ListMembersResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	app, err := s.app(ctx)
	if err != nil {
		return nil, err
	}
	members, ok := s.members[app+"/"+r.GetOrganizationId()]
	if !ok {
		return nil, status.Error(codes.NotFound, "no such organization")
	}
	const page = 2
	from, _ := strconv.Atoi(r.GetPageToken())
	out := &accessv1.ListMembersResponse{}
	for _, m := range members[from:min(from+page, len(members))] {
		out.Members = append(out.Members, &accessv1.Member{UserId: m.UserID, Roles: m.Roles})
	}
	if from+page < len(members) {
		out.NextPageToken = strconv.Itoa(from + page)
	}
	return out, nil
}

// ListUsersWithRoles serves those who hold any of some roles in the app, two to a
// page, but for the disabled.
func (s *Server) ListUsersWithRoles(ctx context.Context, r *accessv1.ListUsersWithRolesRequest) (*accessv1.ListUsersWithRolesResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	app, err := s.app(ctx)
	if err != nil {
		return nil, err
	}
	var found []*accessv1.UserRoles
	for _, key := range slices.Sorted(maps.Keys(s.users)) {
		id, ok := strings.CutPrefix(key, app+"/")
		if u := s.users[key]; ok && !u.Disabled && slices.ContainsFunc(u.Roles, func(x string) bool { return slices.Contains(r.GetRoles(), x) }) {
			found = append(found, &accessv1.UserRoles{UserId: id, Roles: u.Roles})
		}
	}
	const page = 2
	from, _ := strconv.Atoi(r.GetPageToken())
	out := &accessv1.ListUsersWithRolesResponse{Users: found[from:min(from+page, len(found))]}
	if from+page < len(found) {
		out.NextPageToken = strconv.Itoa(from + page)
	}
	return out, nil
}

// GetAccess serves the roles of a user in the app and its organizations.
func (s *Server) GetAccess(ctx context.Context, r *accessv1.GetAccessRequest) (*accessv1.Access, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	app, err := s.app(ctx)
	if err != nil {
		return nil, err
	}
	out := &accessv1.Access{Roles: s.users[app+"/"+r.GetUserId()].Roles}
	for key, members := range s.members {
		organization, ok := strings.CutPrefix(key, app+"/")
		for _, m := range members {
			if ok && m.UserID == r.GetUserId() {
				out.Organizations = append(out.Organizations, &accessv1.Membership{Organization: &accessv1.Organization{OrganizationId: organization}, Roles: m.Roles})
			}
		}
	}
	return out, nil
}

// ListPushTargets serves the targets of a user.
func (s *Server) ListPushTargets(ctx context.Context, r *userv1.ListPushTargetsRequest) (*userv1.ListPushTargetsResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	app, err := s.app(ctx)
	if err != nil {
		return nil, err
	}
	out := &userv1.ListPushTargetsResponse{}
	for _, t := range s.targets[app+"/"+r.GetUserId()] {
		out.PushTargets = append(out.PushTargets, &userv1.PushTarget{SessionId: t.SessionID, Provider: t.Provider, Token: t.Token, Environment: t.Environment})
	}
	return out, nil
}

// UnregisterPushToken records the token.
func (s *Server) UnregisterPushToken(ctx context.Context, r *userv1.UnregisterPushTokenRequest) (*userv1.UnregisterPushTokenResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	app, err := s.app(ctx)
	if err != nil {
		return nil, err
	}
	s.unregistered = append(s.unregistered, app+"/"+r.GetProvider()+":"+r.GetToken())
	return &userv1.UnregisterPushTokenResponse{}, nil
}
