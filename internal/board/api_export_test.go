package board

type APIRoute struct {
	Method   string
	Path     string
	Fallback bool
}

func APIRoutes() []APIRoute {
	out := make([]APIRoute, 0, len(apiRoutes)+len(apiFallbacks))
	for _, rt := range apiRoutes {
		out = append(out, APIRoute{Method: rt.method, Path: rt.path})
	}
	for _, rt := range apiFallbacks {
		out = append(out, APIRoute{Method: rt.method, Path: rt.path, Fallback: true})
	}
	return out
}
