package conf

// Bootstrap 对齐 Kratos conf 习惯。生产可换成 proto + YAML。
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
	// Driver: local | postgres
	Driver      string `json:"driver"`
	LocalDir    string `json:"local_dir"`
	PostgresDSN string `json:"postgres_dsn"`
}
