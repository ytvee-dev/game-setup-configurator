package whitewind

import "testing"

func TestPaginationLinkCandidates(t *testing.T) {
	section, err := parseHTTPURL("https://shop.kz/offers/videokarty/")
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name, href string
		relNext    bool
		page       int
		valid      bool
	}{
		{name: "later page", href: "?PAGEN_2=4", page: 4, valid: true},
		{name: "previous page", href: "?PAGEN_2=1", page: 1, valid: true},
		{name: "wrong section", href: "/offers/other/?PAGEN_2=4"},
		{name: "foreign origin", href: "//shop.example/offers/videokarty/?PAGEN_2=4"},
		{name: "foreign previous page", href: "//shop.example/offers/videokarty/?PAGEN_2=1", valid: true},
		{name: "malformed path", href: "/offers/%xx/?PAGEN_2=4"},
		{name: "malformed page number", href: "?PAGEN_2=%xx"},
		{name: "duplicate numbers", href: "?PAGEN_2=1&PAGEN_2=4"},
		{name: "missing page on an explicit next link", href: "/offers/videokarty/", relNext: true},
		{name: "page number used inside a different parameter", href: "/help/?return=PAGEN_2=4", valid: true},
		{name: "unrelated linked path that mentions the parameter", href: "/help/PAGEN_2=4", valid: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			page, valid := paginationPage(section, tc.href, 2, tc.relNext)
			if page != tc.page || valid != tc.valid {
				t.Fatalf("paginationPage(%q) = (%d, %t), want (%d, %t)", tc.href, page, valid, tc.page, tc.valid)
			}
		})
	}
}
