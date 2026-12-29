package entryrepo

// NewFakeGitHub lets tests that need testutil, which imports this package, use the fake GitHub
var NewFakeGitHub = newFakeGitHub

func (f *fakeGitHub) Files() map[string]string { return f.files() }
