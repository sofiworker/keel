package core

type Result struct {
}

type Venv interface {
	Exec(cmd string, args ...interface{}) (*Result, error)
}

type Workspace struct {
	whiteList []string
	blackList []string
}

func NewWorkspace() *Workspace {
	return &Workspace{}
}

func (w *Workspace) Exec(cmd string, args ...interface{}) (*Result, error) {
	// 执行黑白名单或者请求判断
	// w.blackList
	//
	return nil, nil
}
