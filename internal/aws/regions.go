package aws

import "regexp"

// Regions are the commercial AWS regions offered in the region picker. Any
// other region can still be typed by name.
var Regions = []string{
	"us-east-1", "us-east-2", "us-west-1", "us-west-2",
	"ca-central-1", "ca-west-1", "mx-central-1", "sa-east-1",
	"eu-west-1", "eu-west-2", "eu-west-3",
	"eu-central-1", "eu-central-2", "eu-north-1", "eu-south-1", "eu-south-2",
	"af-south-1", "il-central-1", "me-central-1", "me-south-1",
	"ap-south-1", "ap-south-2", "ap-east-1", "ap-east-2",
	"ap-northeast-1", "ap-northeast-2", "ap-northeast-3",
	"ap-southeast-1", "ap-southeast-2", "ap-southeast-3", "ap-southeast-4",
	"ap-southeast-5", "ap-southeast-6", "ap-southeast-7",
}

var regionRE = regexp.MustCompile(`^[a-z]{2}(-gov|-iso[a-z]?)?-[a-z]+-\d+$`)

// ValidRegion reports whether s is shaped like a region name, e.g. eu-west-1.
func ValidRegion(s string) bool { return regionRE.MatchString(s) }
