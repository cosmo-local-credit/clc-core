package safe

import (
	"strings"

	"github.com/ethereum/go-ethereum/common"
)

// PoolDepositTargets returns a withdrawal's explicit destination, including
// within a verified MultiSend. The withdrawal source remains a recovery path.
func PoolDepositTargets(calldata []byte) ([]string, error) {
	exec, err := DecodeExec(calldata)
	if err != nil {
		return nil, err
	}
	transferTo := func(data []byte) []string {
		if len(data) >= 100 && [4]byte(data[:4]) == selector("withdrawLiquidity(address,address,uint256)") {
			return []string{strings.ToLower(common.BytesToAddress(data[48:68]).Hex())}
		}
		return nil
	}
	if exec.Operation == 0 {
		return transferTo(exec.Data), nil
	}
	subs, err := DecodeMultiSend(exec.Data)
	if err != nil {
		return nil, err
	}
	var targets []string
	for _, sub := range subs {
		targets = append(targets, transferTo(sub.Data)...)
	}
	return targets, nil
}
