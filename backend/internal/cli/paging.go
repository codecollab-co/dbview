package cli

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/codecollab-co/dbview/core/errs"
)

// maxListPageSize is the largest --page-size of a listing, the same bound as a query page.
const maxListPageSize = 10000

// Page is meta.page of a listing that was cut into pages. The data stays a plain array.
type Page struct {
	No      int  `json:"no"`
	Size    int  `json:"size"`
	Total   int  `json:"total"`
	HasNext bool `json:"hasNext"`
}

// pageFlags adds --page-no and --page-size to a listing command. Without --page-size the listing is complete.
func pageFlags(cmd *cobra.Command) (no, size *int) {
	no, size = new(int), new(int)
	cmd.Flags().IntVar(no, "page-no", 1, "page number, from 1 (needs --page-size)")
	cmd.Flags().IntVar(size, "page-size", 0, fmt.Sprintf("rows per page, 1 to %d (default: the whole list)", maxListPageSize))
	return no, size
}

// paginate returns the requested page of list. A zero size returns everything and no Page.
func paginate[T any](list []T, no, size int) ([]T, *Page, error) {
	if size == 0 {
		if no > 1 {
			return nil, nil, errs.New(errs.InvalidArgument, "--page-no needs --page-size.").WithDetail("field: page-size")
		}
		return list, nil, nil
	}
	if size < 0 || size > maxListPageSize {
		return nil, nil, errs.Newf(errs.InvalidArgument, "The page size must be between 1 and %d.", maxListPageSize).WithDetail("field: page-size")
	}
	if no < 1 {
		return nil, nil, errs.New(errs.InvalidArgument, "The page number starts at 1.").WithDetail("field: page-no")
	}
	start := min((no-1)*size, len(list))
	end := min(start+size, len(list))
	return list[start:end], &Page{No: no, Size: size, Total: len(list), HasNext: end < len(list)}, nil
}

// pageNote is the line under a human listing that was cut into pages.
func pageNote(p *Page) string {
	if p == nil {
		return ""
	}
	note := fmt.Sprintf("\npage %d, %d in total", p.No, p.Total)
	if p.HasNext {
		note += fmt.Sprintf("; next: --page-no %d", p.No+1)
	}
	return note
}
