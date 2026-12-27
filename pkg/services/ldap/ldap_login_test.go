package ldap

import (
	"errors"
	"testing"

	"github.com/go-ldap/ldap/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/services/login"
)

var defaultLogin = &login.LoginUserQuery{
	Username:  "user",
	Password:  "pwd",
	IpAddress: "192.168.1.1:56433",
}

func TestServer_Login_UserBind_Fail(t *testing.T) {
	connection := &MockConnection{}
	entry := ldap.Entry{}
	result := ldap.SearchResult{Entries: []*ldap.Entry{&entry}}
	connection.setSearchResult(&result)

	connection.BindProvider = func(username, password string) error {
		return &ldap.Error{
			ResultCode: 49,
		}
	}

	cfg := &Config{
		Enabled: true,
	}
	server := &Server{
		cfg: cfg,
		Config: &ServerConfig{
			SearchBaseDNs: []string{"BaseDNHere"},
		},
		Connection: connection,
		log:        log.New("test-logger"),
	}

	_, err := server.Login(defaultLogin)

	assert.ErrorIs(t, err, ErrInvalidCredentials)
}

func TestServer_Login_Search_NoResult(t *testing.T) {
	connection := &MockConnection{}
	result := ldap.SearchResult{Entries: []*ldap.Entry{}}
	connection.setSearchResult(&result)

	connection.BindProvider = func(username, password string) error {
		return nil
	}
	server := &Server{
		Config: &ServerConfig{
			SearchBaseDNs: []string{"BaseDNHere"},
		},
		Connection: connection,
		log:        log.New("test-logger"),
	}

	_, err := server.Login(defaultLogin)
	assert.ErrorIs(t, err, ErrCouldNotFindUser)
}

func TestServer_Login_Search_Error(t *testing.T) {
	connection := &MockConnection{}
	expected := errors.New("Killa-gorilla")
	connection.setSearchError(expected)

	connection.BindProvider = func(username, password string) error {
		return nil
	}
	server := &Server{
		Config: &ServerConfig{
			SearchBaseDNs: []string{"BaseDNHere"},
		},
		Connection: connection,
		log:        log.New("test-logger"),
	}

	_, err := server.Login(defaultLogin)
	assert.ErrorIs(t, err, expected)
}

func TestServer_Login_ValidCredentials(t *testing.T) {
	connection := &MockConnection{}
	entry := ldap.Entry{
		DN: "dn", Attributes: []*ldap.EntryAttribute{
			{Name: "username", Values: []string{"markelog"}},
			{Name: "surname", Values: []string{"Gaidarenko"}},
			{Name: "email", Values: []string{"markelog@gmail.com"}},
			{Name: "name", Values: []string{"Oleg"}},
			{Name: "memberof", Values: []string{"admins"}},
		},
	}
	result := ldap.SearchResult{Entries: []*ldap.Entry{&entry}}
	connection.setSearchResult(&result)

	connection.BindProvider = func(username, password string) error {
		return nil
	}

	cfg := &Config{
		Enabled: true,
	}

	server := &Server{
		cfg: cfg,
		Config: &ServerConfig{
			Attr: AttributeMap{
				Username: "username",
				Name:     "name",
				MemberOf: "memberof",
			},
			SearchBaseDNs: []string{"BaseDNHere"},
		},
		Connection: connection,
		log:        log.New("test-logger"),
	}

	resp, err := server.Login(defaultLogin)
	require.NoError(t, err)
	assert.Equal(t, "markelog", resp.Login)
}

// TestServer_Login_UnauthenticatedBind tests that unauthenticated bind
// is called when there is no admin password or user wildcard in the
// bind_dn.
func TestServer_Login_UnauthenticatedBind(t *testing.T) {
	connection := &MockConnection{}
	entry := ldap.Entry{
		DN: "test",
	}
	result := ldap.SearchResult{Entries: []*ldap.Entry{&entry}}
	connection.setSearchResult(&result)

	connection.UnauthenticatedBindProvider = func() error {
		return nil
	}

	cfg := &Config{
		Enabled: true,
	}

	server := &Server{
		cfg: cfg,
		Config: &ServerConfig{
			SearchBaseDNs: []string{"BaseDNHere"},
		},
		Connection: connection,
		log:        log.New("test-logger"),
	}

	user, err := server.Login(defaultLogin)
	require.NoError(t, err)
	assert.Equal(t, "test", user.AuthId)
	assert.True(t, connection.UnauthenticatedBindCalled)
}

func TestServer_Login_AuthenticatedBind(t *testing.T) {
	connection := &MockConnection{}
	entry := ldap.Entry{
		DN: "test",
	}
	result := ldap.SearchResult{Entries: []*ldap.Entry{&entry}}
	connection.setSearchResult(&result)

	adminUsername := ""
	adminPassword := ""
	username := ""
	password := ""

	i := 0
	connection.BindProvider = func(name, pass string) error {
		i++
		if i == 1 {
			adminUsername = name
			adminPassword = pass
		}

		if i == 2 {
			username = name
			password = pass
		}

		return nil
	}

	cfg := &Config{
		Enabled: true,
	}

	server := &Server{
		cfg: cfg,
		Config: &ServerConfig{
			BindDN:        "killa",
			BindPassword:  "gorilla",
			SearchBaseDNs: []string{"BaseDNHere"},
		},
		Connection: connection,
		log:        log.New("test-logger"),
	}

	user, err := server.Login(defaultLogin)
	require.NoError(t, err)

	assert.Equal(t, "test", user.AuthId)
	assert.True(t, connection.BindCalled)

	assert.Equal(t, "killa", adminUsername)
	assert.Equal(t, "gorilla", adminPassword)

	assert.Equal(t, "test", username)
	assert.Equal(t, "pwd", password)
}

func TestServer_Login_UserWildcardBind(t *testing.T) {
	connection := &MockConnection{}
	entry := ldap.Entry{
		DN: "test",
	}
	connection.setSearchResult(&ldap.SearchResult{Entries: []*ldap.Entry{&entry}})

	authBindUser := ""
	authBindPassword := ""

	connection.BindProvider = func(name, pass string) error {
		authBindUser = name
		authBindPassword = pass
		return nil
	}

	cfg := &Config{
		Enabled: true,
	}

	server := &Server{
		cfg: cfg,
		Config: &ServerConfig{
			BindDN:        "cn=%s,ou=users,dc=grafana,dc=org",
			SearchBaseDNs: []string{"BaseDNHere"},
		},
		Connection: connection,
		log:        log.New("test-logger"),
	}

	_, err := server.Login(defaultLogin)
	require.NoError(t, err)

	assert.Equal(t, "cn=user,ou=users,dc=grafana,dc=org", authBindUser)
	assert.Equal(t, "pwd", authBindPassword)
	assert.True(t, connection.BindCalled)
}

// TestServer_Login_SingleBind_EntrySelection covers the search that follows a
// single bind: the entry that is signed in has to be the one the bind name
// refers to when the search returns more than one entry.
func TestServer_Login_SingleBind_EntrySelection(t *testing.T) {
	newEntry := func(dn, email string) *ldap.Entry {
		return &ldap.Entry{
			DN: dn, Attributes: []*ldap.EntryAttribute{
				{Name: "cn", Values: []string{"user"}},
				{Name: "email", Values: []string{email}},
			},
		}
	}

	people := newEntry("cn=user,ou=people,dc=grafana,dc=org", "user@people.example")
	partners := newEntry("cn=user,ou=partners,dc=grafana,dc=org", "user@partners.example")
	partnersOtherSpelling := newEntry("CN=User, OU=Partners, DC=grafana, DC=org", "user@partners.example")
	archive := newEntry("cn=user,ou=archive,dc=grafana,dc=org", "user@archive.example")

	const (
		dnTemplate  = "cn=%s,ou=partners,dc=grafana,dc=org"
		dnBindName  = "cn=user,ou=partners,dc=grafana,dc=org"
		adTemplate  = "CORP\\%s"
		adBindName  = "CORP\\user"
		upnTemplate = "%s@corp.example"
		upnBindName = "user@corp.example"
	)

	tests := []struct {
		name          string
		bindDN        string
		searchBaseDNs []string
		entries       []*ldap.Entry
		wantBindName  string
		wantAuthID    string
		wantEmail     string
		wantErr       error
	}{
		{
			name:          "DN template, bound entry is returned second",
			bindDN:        dnTemplate,
			searchBaseDNs: []string{"dc=grafana,dc=org"},
			entries:       []*ldap.Entry{people, partners},
			wantBindName:  dnBindName,
			wantAuthID:    partners.DN,
			wantEmail:     "user@partners.example",
		},
		{
			name:          "DN template, bound entry is returned first",
			bindDN:        dnTemplate,
			searchBaseDNs: []string{"dc=grafana,dc=org"},
			entries:       []*ldap.Entry{partners, people},
			wantBindName:  dnBindName,
			wantAuthID:    partners.DN,
			wantEmail:     "user@partners.example",
		},
		{
			name:          "DN template, bound entry differs in case and spacing",
			bindDN:        dnTemplate,
			searchBaseDNs: []string{"dc=grafana,dc=org"},
			entries:       []*ldap.Entry{people, partnersOtherSpelling},
			wantBindName:  dnBindName,
			wantAuthID:    partnersOtherSpelling.DN,
			wantEmail:     "user@partners.example",
		},
		{
			name:          "DN template, several entries and none is the bound entry",
			bindDN:        dnTemplate,
			searchBaseDNs: []string{"dc=grafana,dc=org"},
			entries:       []*ldap.Entry{people, archive},
			wantBindName:  dnBindName,
			wantErr:       ErrInvalidCredentials,
		},
		{
			name:          "DN template, single entry",
			bindDN:        dnTemplate,
			searchBaseDNs: []string{"dc=grafana,dc=org"},
			entries:       []*ldap.Entry{partners},
			wantBindName:  dnBindName,
			wantAuthID:    partners.DN,
			wantEmail:     "user@partners.example",
		},
		{
			name:          "down-level logon name template, single entry",
			bindDN:        adTemplate,
			searchBaseDNs: []string{"dc=grafana,dc=org"},
			entries:       []*ldap.Entry{people},
			wantBindName:  adBindName,
			wantAuthID:    people.DN,
			wantEmail:     "user@people.example",
		},
		{
			name:          "user principal name template, single entry",
			bindDN:        upnTemplate,
			searchBaseDNs: []string{"dc=grafana,dc=org"},
			entries:       []*ldap.Entry{people},
			wantBindName:  upnBindName,
			wantAuthID:    people.DN,
			wantEmail:     "user@people.example",
		},
		{
			name:          "down-level logon name template, same entry found under two search bases",
			bindDN:        adTemplate,
			searchBaseDNs: []string{"dc=grafana,dc=org", "ou=people,dc=grafana,dc=org"},
			entries:       []*ldap.Entry{people},
			wantBindName:  adBindName,
			wantAuthID:    people.DN,
			wantEmail:     "user@people.example",
		},
		{
			name:          "down-level logon name template, several entries",
			bindDN:        adTemplate,
			searchBaseDNs: []string{"dc=grafana,dc=org"},
			entries:       []*ldap.Entry{people, partners},
			wantBindName:  adBindName,
			wantErr:       ErrInvalidCredentials,
		},
		{
			name:          "user principal name template, several entries",
			bindDN:        upnTemplate,
			searchBaseDNs: []string{"dc=grafana,dc=org"},
			entries:       []*ldap.Entry{partners, people},
			wantBindName:  upnBindName,
			wantErr:       ErrInvalidCredentials,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			connection := &MockConnection{}
			connection.setSearchResult(&ldap.SearchResult{Entries: tt.entries})

			var bindNames []string
			connection.BindProvider = func(name, pass string) error {
				bindNames = append(bindNames, name)
				return nil
			}

			server := &Server{
				cfg: &Config{Enabled: true},
				Config: &ServerConfig{
					BindDN: tt.bindDN,
					Attr: AttributeMap{
						Username: "cn",
						Email:    "email",
					},
					SearchBaseDNs: tt.searchBaseDNs,
				},
				Connection: connection,
				log:        log.New("test-logger"),
			}

			user, err := server.Login(defaultLogin)

			// The user name and password are sent once, with the bind name
			// built from the template.
			assert.Equal(t, []string{tt.wantBindName}, bindNames)

			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				assert.Nil(t, user)
				return
			}

			require.NoError(t, err)
			require.NotNil(t, user)
			assert.Equal(t, tt.wantAuthID, user.AuthId)
			assert.Equal(t, tt.wantEmail, user.Email)
			assert.Equal(t, "user", user.Login)
		})
	}
}
