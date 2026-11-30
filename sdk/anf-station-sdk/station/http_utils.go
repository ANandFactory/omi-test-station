package station

import (
	"fmt"
	"os/exec"
	"strings"
)

func httpGet(url string, timeoutSec int) (map[string]interface{}, error) {
	cmd := exec.Command("curl", "-s", "-m", fmt.Sprintf("%d", timeoutSec), url)
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	result := map[string]interface{}{}
	s := strings.TrimSpace(string(out))
	if !strings.HasPrefix(s, "{") {
		return nil, fmt.Errorf("not JSON")
	}
	s = strings.Trim(s, "{}")
	for _, pair := range strings.Split(s, ",") {
		kv := strings.SplitN(pair, ":", 2)
		if len(kv) == 2 {
			k := strings.Trim(strings.TrimSpace(kv[0]), `"`)
			v := strings.Trim(strings.TrimSpace(kv[1]), `"`)
			result[k] = v
		}
	}
	return result, nil
}
