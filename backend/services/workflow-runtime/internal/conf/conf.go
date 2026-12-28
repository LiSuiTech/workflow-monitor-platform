package conf

type Bootstrap struct {
	Server Server `json:"server"`
	Data   Data   `json:"data"`
}

type Server struct {
	HTTP HTTP `json:"http"`
}

type HTTP struct {
	Addr string `json:"addr"`
}

type Data struct {
	Driver       string `json:"driver"`
	LocalDir     string `json:"local_dir"`
	PostgresDSN  string `json:"postgres_dsn"`
	RuntimeState string `json:"runtime_state"` // memory | redis
	RedisAddr    string `json:"redis_addr"`
}
