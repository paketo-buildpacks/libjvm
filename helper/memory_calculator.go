/*
 * Copyright 2018-2020 the original author or authors.
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *      https://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */

package helper

import (
	"errors"
	"fmt"
	"io/fs"
	"io/ioutil"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/mattn/go-shellwords"

	"github.com/paketo-buildpacks/libpak/bard"

	"github.com/paketo-buildpacks/libjvm/calc"
	"github.com/paketo-buildpacks/libjvm/count"
)

const (
	ClassLoadFactor          = 0.35
	DefaultHeadroom          = 0
	DefaultMemoryLimitPathV1 = "/sys/fs/cgroup/memory/memory.limit_in_bytes"
	DefaultMemoryLimitPathV2 = "/sys/fs/cgroup/memory.max"
	DefaultMemoryInfoPath    = "/proc/meminfo"
	DefaultThreadCount       = 250
	MaxJVMSize               = 64 * calc.Tebi
	UnsetTotalMemory         = int64(9_223_372_036_854_771_712)
)

// classpathOptions are the JVM options that place libraries on the classpath of an
// application, see https://docs.oracle.com/en/java/javase/17/docs/specs/man/java.html. They are
// matched case insensitively, which is more forgiving than the java command itself.
var classpathOptions = map[string]bool{
	"-cp":          true,
	"-classpath":   true,
	"--class-path": true,
}

type MemoryCalculator struct {
	Logger            bard.Logger
	MemoryLimitPathV1 string
	MemoryLimitPathV2 string
	MemoryInfoPath    string
}

func (m MemoryCalculator) Execute() (map[string]string, error) {
	var (
		err error
		c   = calc.Calculator{
			HeadRoom:    DefaultHeadroom,
			ThreadCount: DefaultThreadCount,
		}
		deprecatedHeadroom bool
	)

	if s, ok := os.LookupEnv("BPL_JVM_HEADROOM"); ok {
		if c.HeadRoom, err = strconv.Atoi(s); err != nil {
			return nil, fmt.Errorf("unable to convert $BPL_JVM_HEADROOM=%s to integer\n%w", s, err)
		}
		deprecatedHeadroom = true
		m.Logger.Info("WARNING: BPL_JVM_HEADROOM is deprecated and will be removed, please switch to BPL_JVM_HEAD_ROOM")
	}

	if s, ok := os.LookupEnv("BPL_JVM_HEAD_ROOM"); ok {
		if c.HeadRoom, err = strconv.Atoi(s); err != nil {
			return nil, fmt.Errorf("unable to convert $BPL_JVM_HEAD_ROOM=%s to integer\n%w", s, err)
		}
		if deprecatedHeadroom {
			m.Logger.Info("WARNING: You have set both BPL_JVM_HEAD_ROOM and BPL_JVM_HEADROOM. BPL_JVM_HEADROOM has been deprecated, so it will be ignored.")
		}
	}

	var values []string
	opts, ok := os.LookupEnv("JAVA_TOOL_OPTIONS")
	if ok {
		values = append(values, opts)
	}

	if s, ok := os.LookupEnv("BPL_JVM_LOADED_CLASS_COUNT"); ok {
		if c.LoadedClassCount, err = strconv.Atoi(s); err != nil {
			return nil, fmt.Errorf("unable to convert $BPL_JVM_LOADED_CLASS_COUNT=%s to integer\n%w", s, err)
		}
	} else {
		appPath, ok := os.LookupEnv("BPI_APPLICATION_PATH")
		if !ok {
			return nil, fmt.Errorf("$BPI_APPLICATION_PATH must be set")
		}

		var jvmClassCount int
		if jvmCountStr, ok := os.LookupEnv("BPI_JVM_CLASS_COUNT"); !ok {
			return nil, fmt.Errorf("$BPI_JVM_CLASS_COUNT must be set")
		} else {
			if jvmClassCount, err = strconv.Atoi(jvmCountStr); err != nil {
				return nil, fmt.Errorf("unable to convert $BPI_JVM_CLASS_COUNT=%s to integer\n%w", jvmCountStr, err)
			}
		}

		agentClassCount, agentPaths, err := m.countAgentClasses(opts)
		if err != nil {
			return nil, err
		}

		staticAdjustment := 0
		adjustmentFactor := uint64(100)
		if adj, ok := os.LookupEnv("BPL_JVM_CLASS_ADJUSTMENT"); ok {
			if strings.HasSuffix(adj, "%") {
				if adjustmentFactor, err = strconv.ParseUint(strings.TrimSuffix(adj, "%"), 10, 32); err != nil {
					return nil, fmt.Errorf("unable to parse $BPL_JVM_CLASS_ADJUSTMENT %s as a percentage\n%w", adj, err)
				}
			} else {
				if staticAdjustment, err = strconv.Atoi(adj); err != nil {
					return nil, fmt.Errorf("unable to parse $BPL_JVM_CLASS_ADJUSTMENT %s as an integer\n%w", adj, err)
				}
			}
		}

		appClassCount, err := count.Classes(appPath)
		if err != nil {
			return nil, fmt.Errorf("unable to determine class count\n%w", err)
		}

		// the application path and the agent JARs are counted elsewhere, and $JAVA_OPTS is only
		// folded into $JAVA_TOOL_OPTIONS by the java-opts helper, which an image is free not to
		// contribute, so look at both of them
		classpathClassCount, err := m.CountClasspathClasses(append([]string{appPath}, agentPaths...), opts, os.Getenv("JAVA_OPTS"))
		if err != nil {
			return nil, err
		}

		totalClasses := float64(jvmClassCount+appClassCount+agentClassCount+classpathClassCount+staticAdjustment) * (float64(adjustmentFactor) / 100.0)

		m.Logger.Debugf("Memory Calculation: (%d%% * (%d + %d + %d + %d + %d)) * %0.2f", adjustmentFactor, jvmClassCount, appClassCount, agentClassCount, classpathClassCount, staticAdjustment, ClassLoadFactor)
		c.LoadedClassCount = int(totalClasses * ClassLoadFactor)
	}

	if threadCount, ok := os.LookupEnv("BPL_JVM_THREAD_COUNT"); ok {
		if c.ThreadCount, err = strconv.Atoi(threadCount); err != nil {
			return nil, fmt.Errorf("unable to convert $BPL_JVM_THREAD_COUNT=%s to integer\n%w", threadCount, err)
		}
	}

	totalMemory := m.getMemoryLimitFromPath(m.MemoryLimitPathV1)
	if totalMemory == UnsetTotalMemory {
		totalMemory = m.getMemoryLimitFromPath(m.MemoryLimitPathV2)
	}

	if totalMemory == UnsetTotalMemory {
		if b, err := ioutil.ReadFile(m.MemoryInfoPath); err != nil && !os.IsNotExist(err) {
			m.Logger.Infof(`WARNING: failed to read %q: %s`, m.MemoryInfoPath, err)
		} else if err == nil {
			if mem, err := parseMemInfo(string(b)); err != nil {
				m.Logger.Infof(`WARNING: failed to parse available memory from path %q: %s`, m.MemoryInfoPath, err)
			} else {
				m.Logger.Infof("Calculating JVM memory based on %s available memory", calc.Size{Value: mem}.String())
				m.Logger.Info("For more information on this calculation, see https://paketo.io/docs/reference/java-reference/#memory-calculator")
				totalMemory = mem
			}
		}
	}

	if totalMemory == UnsetTotalMemory {
		m.Logger.Info("WARNING: Unable to determine memory limit. Configuring JVM for 1G container.")
		c.TotalMemory = calc.Size{Value: calc.Gibi}
	} else if totalMemory > MaxJVMSize {
		m.Logger.Info("WARNING: Container memory limit too large. Configuring JVM for 64T container.")
		c.TotalMemory = calc.Size{Value: MaxJVMSize}
	} else {
		c.TotalMemory = calc.Size{Value: totalMemory}
	}

	r, err := c.Calculate(opts)
	if err != nil {
		return nil, fmt.Errorf("unable to calculate memory configuration\n%w", err)
	}

	var calculated []string
	if r.DirectMemory.Provenance != calc.UserConfigured {
		calculated = append(calculated, r.DirectMemory.String())
	}
	if r.Heap.Provenance != calc.UserConfigured {
		calculated = append(calculated, r.Heap.String())
	}
	if r.Metaspace.Provenance != calc.UserConfigured {
		calculated = append(calculated, r.Metaspace.String())
	}
	if r.ReservedCodeCache.Provenance != calc.UserConfigured {
		calculated = append(calculated, r.ReservedCodeCache.String())
	}
	if r.Stack.Provenance != calc.UserConfigured {
		calculated = append(calculated, r.Stack.String())
	}
	values = append(values, calculated...)

	m.Logger.Infof("Calculated JVM Memory Configuration: %s (Total Memory: %s, Thread Count: %d, Loaded Class Count: %d, Headroom: %d%%)",
		strings.Join(calculated, " "), c.TotalMemory, c.ThreadCount, c.LoadedClassCount, c.HeadRoom)

	return map[string]string{"JAVA_TOOL_OPTIONS": strings.Join(values, " ")}, nil
}

func (m MemoryCalculator) getMemoryLimitFromPath(memoryLimitPath string) int64 {
	if b, err := ioutil.ReadFile(memoryLimitPath); err != nil && !os.IsNotExist(err) {
		m.Logger.Infof("WARNING: Unable to read %s: %s", memoryLimitPath, err)
	} else if err == nil {
		limit := strings.TrimSpace(string(b))
		if size, err := calc.ParseSize(limit); err != nil {
			if limit == "max" {
				return UnsetTotalMemory
			}
			m.Logger.Infof("WARNING: Unable to convert memory limit %q from path %q as int: %s", limit, memoryLimitPath, err)
		} else {
			return size.Value
		}
	}
	return UnsetTotalMemory
}

func parseMemInfo(s string) (int64, error) {
	pattern := `MemAvailable:\s*(\d+)(.*)`
	rp := regexp.MustCompile(pattern)
	if !rp.MatchString(s) {
		return 0, fmt.Errorf("failed to match pattern '%s'", pattern)
	}
	matches := rp.FindStringSubmatch(s)

	num, err := strconv.ParseInt(matches[1], 10, 64)
	if err != nil {
		return 0, fmt.Errorf("unable to convert available memory %s to integer\n%w", matches[1], err)
	}
	unit, err := calc.ParseUnit(matches[2])
	if err != nil {
		return 0, err
	}
	return num * unit, nil
}

// agentPaths returns the JARs referenced by the -javaagent options of the given JVM options.
func agentPaths(opts string) ([]string, error) {
	p, err := shellwords.Parse(opts)
	if err != nil {
		return nil, fmt.Errorf("unable to parse $JAVA_TOOL_OPTIONS\n%w", err)
	}

	var paths []string
	for _, s := range p {
		if strings.HasPrefix(s, "-javaagent:") {
			paths = append(paths, strings.Split(s, ":")[1])
		}
	}

	return paths, nil
}

// CountAgentClasses counts the classes of the JARs referenced by -javaagent options.
func (m MemoryCalculator) CountAgentClasses(opts string) (int, error) {
	classes, _, err := m.countAgentClasses(opts)
	return classes, err
}

// countAgentClasses additionally reports those JARs themselves, so that they are not counted twice
// when one of them is also named on the classpath.
func (m MemoryCalculator) countAgentClasses(opts string) (int, []string, error) {
	paths, err := agentPaths(opts)
	if err != nil {
		return 0, nil, err
	}

	if len(paths) == 0 {
		return 0, nil, nil
	}

	agentClassCount, skippedAgents, err := count.JarClassesFrom(paths...)
	if err != nil {
		return 0, nil, fmt.Errorf("error counting agent jar classes \n%w", err)
	} else if skippedAgents > 0 {
		m.Logger.Infof(`WARNING: could not count classes from all agent jars (skipped %d), class count and metaspace may not be sized correctly`, skippedAgents)
	}

	return agentClassCount, paths, nil
}

// CountClasspathClasses counts the classes of the libraries that are placed on the classpath of
// the application, see ClasspathEntries. A classpath entry that cannot be read is reported and
// skipped rather than failed, as a classpath routinely references optional or generated locations
// which are missing at launch.
func (m MemoryCalculator) CountClasspathClasses(counted []string, jvmOptions ...string) (int, error) {
	entries, err := ClasspathEntries(counted, jvmOptions...)
	if err != nil {
		return 0, err
	}

	if len(entries) == 0 {
		return 0, nil
	}

	m.Logger.Debugf("Counting Classes from Classpath: %s", strings.Join(entries, " "))

	var classpathClassCount int
	for _, entry := range entries {
		c, err := count.JarClasses(entry)
		switch {
		case err == nil:
			classpathClassCount += c
		case errors.Is(err, fs.ErrNotExist):
			m.Logger.Debugf("Skipping Classpath Entry: %s does not exist", entry)
		default:
			m.Logger.Infof(`WARNING: unable to count classes of classpath entry %s, class count and metaspace may not be sized correctly: %s`, entry, err)
		}
	}

	return classpathClassCount, nil
}

// ClasspathEntries returns the locations from which the JVM loads classes over and above the
// application itself. Entries are collected from $CLASSPATH, from $SECURITY_PROVIDERS_CLASSPATH,
// which the security-providers-classpath-9 helper contributes alongside $CLASSPATH, and from the
// value of every classpath option, one of -cp, -classpath or --class-path, found in the given JVM
// options.
//
// The returned entries are absolute with their symbolic links resolved, wildcard entries such as
// lib/* are expanded to the JARs they match, and duplicates are removed. The locations in counted
// are dropped, together with everything at or below them and everything which would make them be
// walked twice: counted holds the application path, which the caller walks in full, as well as the
// JARs behind -javaagent, which the caller counts separately.
func ClasspathEntries(counted []string, jvmOptions ...string) ([]string, error) {
	var entries []string

	for _, name := range []string{"CLASSPATH", "SECURITY_PROVIDERS_CLASSPATH"} {
		if s, ok := os.LookupEnv(name); ok {
			entries = append(entries, filepath.SplitList(s)...)
		}
	}

	for _, options := range jvmOptions {
		if strings.TrimSpace(options) == "" {
			continue
		}

		p, err := shellwords.Parse(options)
		if err != nil {
			return nil, fmt.Errorf("unable to parse JVM options %s\n%w", options, err)
		}

		for i, s := range p {
			option, value, inline := strings.Cut(s, "=")
			if !classpathOptions[strings.ToLower(option)] {
				continue
			}

			if !inline {
				if i+1 >= len(p) {
					continue
				}
				value = p[i+1]
			}

			entries = append(entries, filepath.SplitList(value)...)
		}
	}

	return normalizeClasspathEntries(entries, counted)
}

// normalizeClasspathEntries turns the raw classpath entries into the distinct locations they refer
// to: they are made absolute, their symbolic links are resolved, wildcard entries are expanded to
// the JARs they match and the locations counted already are filtered out.
func normalizeClasspathEntries(entries []string, counted []string) ([]string, error) {
	counted, err := normalizeLocations(counted...)
	if err != nil {
		return nil, err
	}

	var (
		locations []string
		seen      = map[string]bool{}
	)

	add := func(entry string) error {
		paths, err := normalizeLocations(entry)
		if err != nil {
			return err
		}

		for _, path := range paths {
			// an entry which stays a wildcard did not match any JAR, and there is nothing to count
			if filepath.Base(path) == "*" || seen[path] {
				continue
			}

			seen[path] = true
			locations = append(locations, path)
		}

		return nil
	}

	for _, entry := range entries {
		if entry == "" {
			continue
		}

		paths, err := normalizeLocations(entry)
		if err != nil {
			return nil, err
		}

		for _, path := range paths {
			if filepath.Base(path) != "*" {
				if err := add(path); err != nil {
					return nil, err
				}

				continue
			}

			// a lone asterisk places every JAR of the directory on the classpath, in either case of
			// the extension, exactly as the java command expands it
			directory := filepath.Dir(path)
			for _, extension := range count.JarExtensions {
				jars, err := filepath.Glob(filepath.Join(directory, "*"+extension))
				if err != nil {
					return nil, fmt.Errorf("unable to expand classpath entry %s\n%w", path, err)
				}

				for _, jar := range jars {
					if err := add(jar); err != nil {
						return nil, err
					}
				}
			}
		}
	}

	return filterCountedLocations(locations, counted), nil
}

// normalizeLocations makes every location absolute and follows its symbolic links, so that one
// location spelled in different ways is recognized as one location. A location which cannot be
// resolved, e.g. because it is not there, is kept as it is.
func normalizeLocations(locations ...string) ([]string, error) {
	normalized := make([]string, 0, len(locations))

	for _, location := range locations {
		path, err := filepath.Abs(location)
		if err != nil {
			return nil, fmt.Errorf("unable to resolve location %s\n%w", location, err)
		}

		if resolved, err := filepath.EvalSymlinks(path); err == nil {
			path = resolved
		}

		normalized = append(normalized, filepath.Clean(path))
	}

	return normalized, nil
}

// filterCountedLocations keeps the locations which still hold classes nobody has counted: those at
// or below a counted location are counted already, and so is a location which contains one, since
// walking it would cover the counted location a second time. Locations which are walked in full,
// i.e. the counted directories and the kept directories, also swallow the locations below them.
// Locations are visited from the outermost inwards, which keeps the outcome independent of the
// order of the classpath entries.
func filterCountedLocations(locations []string, counted []string) []string {
	sort.Slice(locations, func(i, j int) bool {
		di, dj := pathDepth(locations[i]), pathDepth(locations[j])
		if di != dj {
			return di < dj
		}

		return locations[i] < locations[j]
	})

	countedSet := map[string]bool{}
	var countedDirectories []string
	for _, location := range counted {
		countedSet[location] = true
		if isDirectory(location) {
			countedDirectories = append(countedDirectories, location)
		}
	}

	var (
		kept   []string
		walked = append([]string{}, countedDirectories...) // counted and kept directories alike
	)

	for _, location := range locations {
		// an agent JAR, or the application directory itself, is counted already
		if countedSet[location] {
			continue
		}

		// walking a location which contains a counted directory, the application above all, would
		// count it a second time
		if containsAny(location, countedDirectories) {
			continue
		}

		// everything below a directory which is walked in full is counted by that walk
		if containedBy(location, walked) {
			continue
		}

		kept = append(kept, location)

		if isDirectory(location) {
			walked = append(walked, location)
		}
	}

	return kept
}

// isDirectory reports whether the location exists and is a directory, i.e. whether it is walked in
// full rather than counted as the single JAR it is.
func isDirectory(location string) bool {
	info, err := os.Stat(location)
	return err == nil && info.IsDir()
}

// containedBy reports whether any of containers is location itself or holds it.
func containedBy(location string, containers []string) bool {
	for _, container := range containers {
		if contains(container, location) {
			return true
		}
	}

	return false
}

// containsAny reports whether location holds any of the containers, i.e. whether walking location
// would walk one of them a second time.
func containsAny(location string, containers []string) bool {
	for _, container := range containers {
		if contains(location, container) {
			return true
		}
	}

	return false
}

// contains reports whether container is path itself, or an ancestor of it.
func contains(container string, path string) bool {
	return container == path || strings.HasPrefix(path, withTrailingSeparator(container))
}

func withTrailingSeparator(path string) string {
	if strings.HasSuffix(path, string(filepath.Separator)) {
		return path
	}

	return path + string(filepath.Separator)
}

func pathDepth(path string) int {
	return strings.Count(path, string(filepath.Separator))
}
