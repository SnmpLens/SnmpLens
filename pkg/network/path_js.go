package network

import "context"

// PathOffered is nothing in a page, which sends no probe.
func PathOffered() PathOffer { return PathOffer{} }

// FollowPath answers ErrNoTrace in a browser.
func FollowPath(context.Context, PathRequest, func(PathNews)) error { return ErrNoTrace }

// FindLargest answers ErrNoNetwork in a browser.
func FindLargest(context.Context, string, func(PathLargest)) (PathLargest, error) {
	return PathLargest{}, ErrNoNetwork
}
