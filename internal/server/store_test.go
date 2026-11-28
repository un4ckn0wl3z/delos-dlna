package server

import "testing"

func TestPasswordsAndTokens(t *testing.T) {
	s, err := openStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AddUser("ann", "secret1", true); err != nil {
		t.Fatal(err)
	}
	if err := s.AddUser("ANN", "secret2", false); err == nil {
		t.Fatal("names are case-insensitive: ANN is taken")
	}
	if err := s.AddUser("bad name!", "secret2", false); err == nil {
		t.Fatal("bad name accepted")
	}
	if _, _, err := s.Login("ann", "nope", "d", "1.2.3.4"); err == nil {
		t.Fatal("wrong password accepted")
	}
	tok, u, err := s.Login("Ann", "secret1", "tv room", "1.2.3.4")
	if err != nil || !u.Admin || u.Hash != "" {
		t.Fatalf("login: %v %+v", err, u)
	}
	if s.Check(tok, "1.2.3.4") == nil || s.Check(tok+"x", "1.2.3.4") != nil {
		t.Fatal("token check")
	}
	if err := s.DeleteUser("ann"); err == nil {
		t.Fatal("the last admin must stay")
	}
	s.RevokeToken(tok)
	if s.Check(tok, "") != nil {
		t.Fatal("revoked token still works")
	}
	// reopened from disk
	s2, _ := openStore(s.dir)
	if s2.User("ann") == nil || !checkPassword(s2.User("ann").Hash, "secret1") {
		t.Fatal("users not saved")
	}
}

func TestKindFor(t *testing.T) {
	cases := map[[2]string]string{
		{"auto", "Show/Season 1/Show.S01E02.mkv"}: "episode",
		{"auto", "Film (2020)/Film.2020.mkv"}:     "movie",
		{"tv", "Show/Season 2/03 - Title.mkv"}:    "episode",
		{"music", "A/B/01 - Song.flac"}:           "music",
		{"movies", "Show.S01E02.mkv"}:             "movie",
	}
	for in, want := range cases {
		if got := kindFor(in[0], in[1]); got != want {
			t.Errorf("%v: %s, want %s", in, got, want)
		}
	}
}
