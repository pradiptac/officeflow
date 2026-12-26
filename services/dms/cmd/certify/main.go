// Command certify makes the certificates for the connections between our programs. It
// runs before the others start, and it is the only one that sees the key of the authority.
//
//	certify PROGRAM[,OTHER_NAME...][=USER_ID] ...   make those that are missing
//	certify renew                                       make all again; then every program must start again
package main

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/pradiptac/officeflow/services/dms/internal/platform/encrypt"
)

const ourUser = 65532 // of the image

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: certify PROGRAM[,OTHER_NAME...][=USER_ID] ... | renew")
	}
	a := encrypt.Authority{Private: "/authority", Shared: "/certificates", Owner: func(path string, user int) error { return os.Chown(path, user, -1) }}
	renew := len(args) == 1 && args[0] == "renew"
	if err := a.Open(renew); err != nil || renew {
		return err
	}
	for _, arg := range args {
		names, id, given := strings.Cut(arg, "=")
		all := strings.Split(names, ",")
		p := encrypt.Program{Name: all[0], Hosts: all[1:], User: ourUser}
		if given {
			var err error
			if p.User, err = strconv.Atoi(id); err != nil {
				return fmt.Errorf("%q: the user must be a number", arg)
			}
		}
		if err := a.Ensure(p); err != nil {
			return err
		}
	}
	return nil
}
