package desktop

import "testing"

func TestDocumentPicturesStandAloneOrStayLinks(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"a\n![](s/x.png)\nb", "a\n\n![](s/x.png)\n\nb"},
		{"> a\n> ![c](x.png)\n> b", "> a\n>\n> ![c](x.png)\n>\n> b"},
		{"- ![](x.png)\n- two", "- ![](x.png)\n\n- two"},
		{"see ![](s/a_b.png) here", `see [a\_b.png](s/a_b.png) here`},
		{"see ![cap](x.png) here", "see [cap](x.png) here"},
		{"![w](https://e.example/x.png)", "[w](https://e.example/x.png)"},
		{"[![badge](x.png)](y.md)", "[badge](y.md)"},
		{"| a |\n| - |\n| ![](x.png) |", "| a |\n| - |\n| [x.png](x.png) |"},
		{"```\n![](x.png)\n```", "```\n![](x.png)\n```"},
		{"`![](x.png)`", "`![](x.png)`"},
	} {
		if got := documentPictures(c.in); got != c.want {
			t.Errorf("%q: got %q, want %q", c.in, got, c.want)
		}
	}
}
