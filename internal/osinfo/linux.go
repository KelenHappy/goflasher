package osinfo

import (
	"bufio"
	"bytes"
	"slices"
	"strings"
)

// maxInfoFile bounds the small text files the Linux detectors read.
const maxInfoFile = 64 << 10

// linuxMarkers are files and directories that only Linux live and installer
// media carry, used when no release file names the distribution.
var (
	linuxMarkerDirs  = []imagePath{"casper", "live", "liveos", "isolinux", "boot/grub", "boot/grub2", "arch", "images/pxeboot", "syslinux"}
	linuxMarkerFiles = []imagePath{"efi/boot/grubx64.efi", "efi/boot/grubaa64.efi", "boot/grub/grub.cfg", "efi/boot/grub.cfg"}
)

// digits are the characters of a release number.
const digits = "0123456789"

// word is one field of a volume label or description line, such as amd64.
type word string

func (w word) lower() word { return word(strings.ToLower(string(w))) }

// arch is the architecture w spells, or "".
func (w word) arch() string { return normArch(string(w)) }

func (w word) startsWithDigit() bool { return strings.TrimLeft(string(w), digits) != string(w) }

func (w word) isNumber() bool { return w != "" && strings.TrimLeft(string(w), digits) == "" }

// isVersion reports a word made of digits and dots that starts with a digit,
// such as 10 or 24.04.1.
func (w word) isVersion() bool {
	return w.startsWithDigit() && strings.TrimLeft(string(w), digits+".") == ""
}

func (w word) isFedoraRelease() bool { return len(w) == 2 && w.isNumber() }

func (w word) isLabelNoise() bool { return w.arch() != "" || labelNoise[w.lower()] }

type wordList []word

// arch is the first architecture among the words, or "".
func (l wordList) arch() string {
	for _, w := range l {
		if a := w.arch(); a != "" {
			return a
		}
	}
	return ""
}

// imageText is one line of image text made safe for display by clean.
type imageText string

// words splits t at spaces and the punctuation labels and descriptions use
// between fields.
func (t imageText) words() wordList {
	var words wordList
	for field := range strings.FieldsFuncSeq(string(t), isWordSeparator) {
		words = append(words, word(field))
	}
	return words
}

func isWordSeparator(r rune) bool { return strings.ContainsRune("- (),", r) }

// release splits "Ubuntu 24.04.1 LTS" into a name and a version, which begins
// at the first word after the name that starts with a digit.
func (t imageText) release() System {
	fields := strings.Fields(string(t))
	for i, field := range fields {
		if i > 0 && word(field).startsWithDigit() {
			return System{Name: strings.Join(fields[:i], " "), Version: strings.Join(fields[i:], " ")}
		}
	}
	return System{Name: string(t)}
}

// infoFile is the content of a small text file that describes the media.
type infoFile []byte

func readInfo(src source, path imagePath) (infoFile, bool) {
	data, err := src.readFile(path, maxInfoFile)
	return data, err == nil
}

// lines returns every line cleaned; there is always at least one.
func (f infoFile) lines() []imageText {
	var lines []imageText
	for line := range strings.SplitSeq(string(f), "\n") {
		lines = append(lines, imageText(clean(line)))
	}
	return lines
}

func detectLinux(src source, label volumeLabel) (System, bool) {
	for _, detect := range []func(source, volumeLabel) (System, bool){fromTreeinfo, fromDiskInfo, fromDiscinfo, fromArchLabel, fromFedoraLabel, fromDistroLabel} {
		if s, ok := detect(src, label); ok {
			s.Family = Linux
			return s, true
		}
	}
	if !hasLinuxMarkers(src) {
		return System{}, false
	}
	s := System{Family: Linux, Name: string(label)}
	if s.Name == "" {
		s.Name = "Linux"
	}
	s.Arch = label.words().arch()
	return s, true
}

func hasLinuxMarkers(src source) bool {
	for _, d := range linuxMarkerDirs {
		if src.hasDir(d) {
			return true
		}
	}
	return hasAnyFile(src, linuxMarkerFiles)
}

// fromTreeinfo reads the productmd .treeinfo that Fedora, RHEL, CentOS,
// Rocky and AlmaLinux installer media carry.
func fromTreeinfo(src source, _ volumeLabel) (System, bool) {
	file, ok := readInfo(src, ".treeinfo")
	if !ok {
		return System{}, false
	}
	ini := file.ini()
	d := distro{
		name:    ini.first("release.name", "general.family", "product.name"),
		variant: ini.first("general.variant", "variant.name"),
	}
	if d.name == "" {
		return System{}, false
	}
	return System{
		Name:    d.fullName(),
		Version: ini.first("release.version", "general.version", "product.version"),
		Arch:    normArch(ini.first("tree.arch", "general.arch")),
	}, true
}

// distro is the distribution name and variant a .treeinfo records.
type distro struct {
	name, variant string
}

// fullName appends the variant to the name unless it adds nothing: the
// netinstall "Everything" variant, or one the name already contains.
func (d distro) fullName() string {
	if d.variant == "" || d.variant == "Everything" {
		return d.name
	}
	if strings.Contains(d.name, d.variant) {
		return d.name
	}
	return d.name + " " + d.variant
}

// iniKey is a lower-case "section.key" name.
type iniKey string

type iniFile map[iniKey]string

// first returns the value of the first key that has one, or "".
func (f iniFile) first(keys ...iniKey) string {
	for _, k := range keys {
		if v := f[k]; v != "" {
			return v
		}
	}
	return ""
}

// ini flattens an INI file to its keys with cleaned values.
func (f infoFile) ini() iniFile {
	out := iniFile{}
	section := ""
	sc := bufio.NewScanner(bytes.NewReader(f))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		switch {
		case line == "" || line[0] == '#' || line[0] == ';':
		case line[0] == '[' && line[len(line)-1] == ']':
			section = strings.ToLower(strings.TrimSpace(line[1 : len(line)-1]))
		default:
			key, value, ok := strings.Cut(line, "=")
			if ok {
				out[iniKey(section+"."+strings.ToLower(strings.TrimSpace(key)))] = clean(value)
			}
		}
	}
	return out
}

// fromDiskInfo reads .disk/info, the one-line description Debian, Ubuntu and
// their derivatives ship, such as
// Ubuntu 24.04.1 LTS "Noble Numbat" - Release amd64 (20240827).
func fromDiskInfo(src source, _ volumeLabel) (System, bool) {
	file, ok := readInfo(src, ".disk/info")
	if !ok {
		return System{}, false
	}
	line := file.lines()[0]
	s := line.beforeDetails().release()
	s.Arch = line.words().arch()
	return s, s.Name != ""
}

// beforeDetails is the part of a .disk/info line ahead of the quoted code
// name, the parenthesized date and the " - " build description.
func (t imageText) beforeDetails() imageText {
	head := string(t)
	if i := strings.IndexAny(head, "\"("); i >= 0 {
		head = head[:i]
	}
	head, _, _ = strings.Cut(head, " - ")
	return imageText(strings.TrimSpace(head))
}

// fromDiscinfo reads .discinfo: a timestamp, the release ("Fedora 40" or just
// "40"), and the architecture, one per line.
func fromDiscinfo(src source, _ volumeLabel) (System, bool) {
	file, ok := readInfo(src, ".discinfo")
	if !ok {
		return System{}, false
	}
	lines := file.lines()
	if len(lines) < 3 {
		return System{}, false
	}
	// A release line that is only a number ("40") does not name the system.
	s := lines[1].release()
	if s.Name == "" || word(s.Name).startsWithDigit() {
		return System{}, false
	}
	s.Arch = word(lines[2]).arch()
	return s, true
}

// fromArchLabel recognizes Arch Linux media, labelled ARCH_YYYYMM.
func fromArchLabel(src source, label volumeLabel) (System, bool) {
	date, ok := strings.CutPrefix(string(label), "ARCH_")
	if !ok || !src.hasDir("arch") {
		return System{}, false
	}
	s := System{Name: "Arch Linux", Arch: "x86_64"}
	if len(date) == 6 && word(date).isNumber() {
		s.Version = date[:4] + "." + date[4:]
	}
	return s, true
}

// fedoraVariants expands the variant abbreviations in Fedora volume labels.
var fedoraVariants = map[word]string{
	"ws": "Workstation", "s": "Server", "e": "Everything", "kde": "KDE Plasma Desktop",
	"iot": "IoT", "budgie": "Budgie", "cinnamon": "Cinnamon", "xfce": "Xfce", "lxqt": "LXQt",
	"mate": "MATE", "sway": "Sway", "i3": "i3", "silverblue": "Silverblue", "kinoite": "Kinoite",
}

// fromFedoraLabel recognizes Fedora live media, whose only identification is
// a label such as Fedora-WS-Live-44-1-5.
func fromFedoraLabel(_ source, label volumeLabel) (System, bool) {
	words := label.words()
	if len(words) == 0 || !strings.EqualFold(string(words[0]), "fedora") {
		return System{}, false
	}
	name := "Fedora"
	if variant := words[1:].fedoraVariant(); variant != "" {
		name += " " + variant
	}
	return System{Name: name, Version: words[1:].fedoraRelease(), Arch: words.arch()}, true
}

// fedoraVariant expands the first variant abbreviation among the words.
func (l wordList) fedoraVariant() string {
	for _, w := range l {
		if variant := fedoraVariants[w.lower()]; variant != "" {
			return variant
		}
	}
	return ""
}

// fedoraRelease is the first two-digit word: the release number.
func (l wordList) fedoraRelease() string {
	if i := slices.IndexFunc(l, word.isFedoraRelease); i >= 0 {
		return string(l[i])
	}
	return ""
}

// distroLabels names the distributions whose live media are identified only
// by a volume label such as Rocky-10-2-KDE, keyed by the label's first word.
var distroLabels = map[word]string{
	"rocky": "Rocky Linux", "almalinux": "AlmaLinux", "alma": "AlmaLinux", "centos": "CentOS",
	"opensuse": "openSUSE", "ubuntu": "Ubuntu", "kubuntu": "Kubuntu", "xubuntu": "Xubuntu",
	"debian": "Debian", "linuxmint": "Linux Mint", "mint": "Linux Mint", "kali": "Kali Linux",
	"manjaro": "Manjaro", "nixos": "NixOS", "pop_os": "Pop!_OS", "endeavouros": "EndeavourOS",
	"zorin": "Zorin OS", "elementary": "elementary OS", "rhel": "Red Hat Enterprise Linux",
}

// labelNoise are label words that say nothing about the system itself.
var labelNoise = map[word]bool{"live": true, "dvd": true, "dvd1": true, "boot": true, "netinst": true, "iso": true, "cd": true, "media": true}

// fromDistroLabel reads a known distribution's volume label: its first word
// names the distribution, numeric words form the version, and the remaining
// words name the variant. Only media with Linux boot markers qualify.
func fromDistroLabel(src source, label volumeLabel) (System, bool) {
	words := label.words()
	name, ok := words.distroName()
	if !ok || !hasLinuxMarkers(src) {
		return System{}, false
	}
	fields := words[1:].labelFields()
	if len(fields.variant) != 0 {
		name += " " + strings.Join(fields.variant, " ")
	}
	return System{Name: name, Version: fields.version(), Arch: words.arch()}, true
}

// distroName looks the first word up in distroLabels.
func (l wordList) distroName() (string, bool) {
	if len(l) == 0 {
		return "", false
	}
	name, ok := distroLabels[l[0].lower()]
	return name, ok
}

// labelFields are the version and variant words of a distribution label,
// such as 10, 2 and KDE in Rocky-10-2-KDE.
type labelFields struct {
	numbers []string
	lts     bool
	variant []string
}

func (l wordList) labelFields() labelFields {
	var f labelFields
	for _, w := range l {
		f.add(w)
	}
	return f
}

// add files one label word. Noise and architecture words are dropped, an LTS
// marker counts only after a version number, and at most two variant words
// are kept.
func (f *labelFields) add(w word) {
	switch {
	case w.isLabelNoise():
	case w.isVersion():
		f.addNumber(w)
	case strings.EqualFold(string(w), "lts") && len(f.numbers) != 0:
		f.lts = true
	case len(f.variant) < 2:
		f.variant = append(f.variant, string(w))
	}
}

// addNumber keeps only the numbers before the variant: in Rocky-10-2-KDE-1
// the trailing 1 is a respin, not part of the version.
func (f *labelFields) addNumber(w word) {
	if len(f.variant) == 0 {
		f.numbers = append(f.numbers, string(w))
	}
}

// version joins the numbers with dots (Rocky-10-2 is 10.2) and appends LTS.
func (f labelFields) version() string {
	if len(f.numbers) == 0 {
		return ""
	}
	v := strings.Join(f.numbers, ".")
	if f.lts {
		v += " LTS"
	}
	return v
}
