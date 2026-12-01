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

package helper_test

import (
	"fmt"
	"io/ioutil"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	. "github.com/onsi/gomega"
	"github.com/sclevine/spec"

	"github.com/paketo-buildpacks/libjvm/calc"
	"github.com/paketo-buildpacks/libjvm/helper"
)

func testMemoryCalculator(t *testing.T, context spec.G, it spec.S) {
	var (
		Expect = NewWithT(t).Expect

		applicationPath   string
		memoryLimitPathV1 string
		memoryLimitPathV2 string
		memoryInfoPath    string
		m                 helper.MemoryCalculator
	)

	it.Before(func() {
		var err error

		// the calculation picks up the classpath of the application from the environment, so
		// make sure that nothing inherited from the host interferes with the expectations
		for _, e := range []string{"CLASSPATH", "SECURITY_PROVIDERS_CLASSPATH", "JAVA_TOOL_OPTIONS", "JAVA_OPTS"} {
			Expect(os.Unsetenv(e)).To(Succeed())
		}

		applicationPath, err = ioutil.TempDir("", "memory-calculator-application")
		Expect(err).NotTo(HaveOccurred())

		limitV1, err := ioutil.TempFile("", "memory-calculator-memory-limit-v1")
		Expect(err).NotTo(HaveOccurred())
		Expect(limitV1.Close()).To(Succeed())
		Expect(os.RemoveAll(limitV1.Name())).To(Succeed())
		memoryLimitPathV1 = limitV1.Name()

		limitV2, err := ioutil.TempFile("", "memory-calculator-memory-limit-v2")
		Expect(err).NotTo(HaveOccurred())
		Expect(limitV2.Close()).To(Succeed())
		Expect(os.RemoveAll(limitV2.Name())).To(Succeed())
		memoryLimitPathV2 = limitV2.Name()

		info, err := ioutil.TempFile("", "memory-calculator-memory-info")
		Expect(err).NotTo(HaveOccurred())
		Expect(info.Close()).To(Succeed())
		Expect(os.RemoveAll(info.Name())).To(Succeed())
		memoryInfoPath = info.Name()

		m = helper.MemoryCalculator{
			MemoryLimitPathV1: memoryLimitPathV1,
			MemoryLimitPathV2: memoryLimitPathV2,
			MemoryInfoPath:    memoryInfoPath,
		}
	})

	it.After(func() {
		Expect(os.RemoveAll(applicationPath)).To(Succeed())
		Expect(os.RemoveAll(memoryLimitPathV1)).To(Succeed())
		Expect(os.RemoveAll(memoryLimitPathV2)).To(Succeed())
	})

	it("returns error if $BPI_APPLICATION_PATH is not set", func() {
		_, err := m.Execute()

		Expect(err).To(MatchError("$BPI_APPLICATION_PATH must be set"))
	})

	context("$BPI_APPLICATION_PATH", func() {
		it.Before(func() {
			Expect(os.Setenv("BPI_APPLICATION_PATH", applicationPath)).To(Succeed())
		})

		it.After(func() {
			Expect(os.Unsetenv("BPI_APPLICATION_PATH")).To(Succeed())
		})

		it("returns error if $BPI_JVM_CLASS_COUNT is not set", func() {
			_, err := m.Execute()

			Expect(err).To(MatchError("$BPI_JVM_CLASS_COUNT must be set"))
		})

		context("$BPI_JVM_CLASS_COUNT", func() {
			it.Before(func() {
				Expect(os.Setenv("BPI_JVM_CLASS_COUNT", "100")).To(Succeed())
			})

			it.After(func() {
				Expect(os.Unsetenv("BPI_JVM_CLASS_COUNT")).To(Succeed())
			})

			it("returns default options", func() {
				Expect(m.Execute()).To(Equal(map[string]string{
					"JAVA_TOOL_OPTIONS": "-XX:MaxDirectMemorySize=10M -Xmx522705K -XX:MaxMetaspaceSize=13870K -XX:ReservedCodeCacheSize=240M -Xss1M",
				}))
			})

			context("$BPL_JVM_CLASS_ADJUSTMENT", func() {
				context("set to a static number", func() {
					context("positive number", func() {
						it.Before(func() {
							Expect(os.Setenv("BPL_JVM_CLASS_ADJUSTMENT", "10")).To(Succeed())
						})

						it.After(func() {
							Expect(os.Unsetenv("BPL_JVM_CLASS_ADJUSTMENT")).To(Succeed())
						})

						it("adjusts by a static factor", func() {
							Expect(m.Execute()).To(Equal(map[string]string{
								"JAVA_TOOL_OPTIONS": "-XX:MaxDirectMemorySize=10M -Xmx522688K -XX:MaxMetaspaceSize=13887K -XX:ReservedCodeCacheSize=240M -Xss1M",
							}))
						})
					})

					context("negative number", func() {
						it.Before(func() {
							Expect(os.Setenv("BPL_JVM_CLASS_ADJUSTMENT", "-40")).To(Succeed())
						})

						it.After(func() {
							Expect(os.Unsetenv("BPL_JVM_CLASS_ADJUSTMENT")).To(Succeed())
						})

						it("adjusts by a static factor", func() {
							Expect(m.Execute()).To(Equal(map[string]string{
								"JAVA_TOOL_OPTIONS": "-XX:MaxDirectMemorySize=10M -Xmx522785K -XX:MaxMetaspaceSize=13790K -XX:ReservedCodeCacheSize=240M -Xss1M",
							}))
						})
					})
				})

				context("set to a percentage", func() {
					context("value above 100%", func() {
						it.Before(func() {
							Expect(os.Setenv("BPL_JVM_CLASS_ADJUSTMENT", "110%")).To(Succeed())
						})

						it.After(func() {
							Expect(os.Unsetenv("BPL_JVM_CLASS_ADJUSTMENT")).To(Succeed())
						})

						it("adjusts by a percentage", func() {
							Expect(m.Execute()).To(Equal(map[string]string{
								"JAVA_TOOL_OPTIONS": "-XX:MaxDirectMemorySize=10M -Xmx522688K -XX:MaxMetaspaceSize=13887K -XX:ReservedCodeCacheSize=240M -Xss1M",
							}))
						})
					})

					context("value between 0 and 100%", func() {
						it.Before(func() {
							Expect(os.Setenv("BPL_JVM_CLASS_ADJUSTMENT", "60%")).To(Succeed())
						})

						it.After(func() {
							Expect(os.Unsetenv("BPL_JVM_CLASS_ADJUSTMENT")).To(Succeed())
						})

						it("adjusts by a percentage", func() {
							Expect(m.Execute()).To(Equal(map[string]string{
								"JAVA_TOOL_OPTIONS": "-XX:MaxDirectMemorySize=10M -Xmx522785K -XX:MaxMetaspaceSize=13790K -XX:ReservedCodeCacheSize=240M -Xss1M",
							}))
						})
					})

					context("negative number", func() {
						it.Before(func() {
							Expect(os.Setenv("BPL_JVM_CLASS_ADJUSTMENT", "-40%")).To(Succeed())
						})

						it.After(func() {
							Expect(os.Unsetenv("BPL_JVM_CLASS_ADJUSTMENT")).To(Succeed())
						})

						it("fails", func() {
							_, err := m.Execute()
							Expect(err).To(HaveOccurred())
							Expect(err).To(MatchError(HavePrefix("unable to parse $BPL_JVM_CLASS_ADJUSTMENT %s as a percentage", "-40%")))
						})
					})
				})
			})

			context("$BPL_JVM_HEADROOM", func() {
				it.Before(func() {
					Expect(os.Setenv("BPL_JVM_HEADROOM", "10")).To(Succeed())
				})

				it.After(func() {
					Expect(os.Unsetenv("BPL_JVM_HEADROOM")).To(Succeed())
				})

				it("passes $BPL_JVM_HEADROOM to calculator", func() {
					Expect(m.Execute()).To(Equal(map[string]string{
						"JAVA_TOOL_OPTIONS": "-XX:MaxDirectMemorySize=10M -Xmx417848K -XX:MaxMetaspaceSize=13870K -XX:ReservedCodeCacheSize=240M -Xss1M",
					}))
				})
			})

			context("$BPL_JVM_HEAD_ROOM", func() {
				it.Before(func() {
					Expect(os.Setenv("BPL_JVM_HEAD_ROOM", "10")).To(Succeed())
				})

				it.After(func() {
					Expect(os.Unsetenv("BPL_JVM_HEAD_ROOM")).To(Succeed())
				})

				it("passes $BPL_JVM_HEAD_ROOM to calculator", func() {
					Expect(m.Execute()).To(Equal(map[string]string{
						"JAVA_TOOL_OPTIONS": "-XX:MaxDirectMemorySize=10M -Xmx417848K -XX:MaxMetaspaceSize=13870K -XX:ReservedCodeCacheSize=240M -Xss1M",
					}))
				})
			})

			context("$BPL_JVM_HEADROOM and $BPL_JVM_HEAD_ROOM", func() {
				it.Before(func() {
					Expect(os.Setenv("BPL_JVM_HEADROOM", "20")).To(Succeed())
					Expect(os.Setenv("BPL_JVM_HEAD_ROOM", "10")).To(Succeed())
				})

				it.After(func() {
					Expect(os.Unsetenv("BPL_JVM_HEADROOM")).To(Succeed())
					Expect(os.Unsetenv("BPL_JVM_HEAD_ROOM")).To(Succeed())
				})

				it("passes $BPL_JVM_HEAD_ROOM to calculator", func() {
					Expect(m.Execute()).To(Equal(map[string]string{
						"JAVA_TOOL_OPTIONS": "-XX:MaxDirectMemorySize=10M -Xmx417848K -XX:MaxMetaspaceSize=13870K -XX:ReservedCodeCacheSize=240M -Xss1M",
					}))
				})
			})

			context("$BPL_JVM_LOADED_CLASS_COUNT", func() {
				it.Before(func() {
					Expect(os.Setenv("BPL_JVM_LOADED_CLASS_COUNT", "100")).To(Succeed())
				})

				it.After(func() {
					Expect(os.Unsetenv("BPL_JVM_LOADED_CLASS_COUNT")).To(Succeed())
				})

				it("passes $BPL_JVM_LOADED_CLASS_COUNT to calculator", func() {
					Expect(m.Execute()).To(Equal(map[string]string{
						"JAVA_TOOL_OPTIONS": "-XX:MaxDirectMemorySize=10M -Xmx522337K -XX:MaxMetaspaceSize=14238K -XX:ReservedCodeCacheSize=240M -Xss1M",
					}))
				})
			})

			context("$BPL_JVM_THREAD_COUNT", func() {
				it.Before(func() {
					Expect(os.Setenv("BPL_JVM_THREAD_COUNT", "100")).To(Succeed())
				})

				it.After(func() {
					Expect(os.Unsetenv("BPL_JVM_THREAD_COUNT")).To(Succeed())
				})

				it("passes $BPL_JVM_THREAD_COUNT to calculator", func() {
					Expect(m.Execute()).To(Equal(map[string]string{
						"JAVA_TOOL_OPTIONS": "-XX:MaxDirectMemorySize=10M -Xmx676305K -XX:MaxMetaspaceSize=13870K -XX:ReservedCodeCacheSize=240M -Xss1M",
					}))
				})
			})

			it("limits total memory to all available memory if no memory limit set", func() {
				const s = `
					MemTotal:       16400152 kB
					MemFree:        10477724 kB
					MemAvailable:   11514136 kB
					Buffers:          112396 kB
				`

				Expect(ioutil.WriteFile(memoryLimitPathV1, strconv.AppendInt([]byte{}, helper.UnsetTotalMemory, 10), 0755)).To(Succeed())
				Expect(ioutil.WriteFile(memoryInfoPath, []byte(s), 0755)).To(Succeed())

				Expect(m.Execute()).To(Equal(map[string]string{
					"JAVA_TOOL_OPTIONS": "-XX:MaxDirectMemorySize=10M -Xmx10988265K -XX:MaxMetaspaceSize=13870K -XX:ReservedCodeCacheSize=240M -Xss1M",
				}))
			})

			it("limits total memory to 1G if unable to get amount of available memory", func() {
				const s = `
					MemTotal:       16400152 kB
					MemFree:        10477724 kB
					MemAvailable:   WILL NOT PARSE
					Buffers:          112396 kB
				`

				Expect(ioutil.WriteFile(memoryLimitPathV1, strconv.AppendInt([]byte{}, helper.UnsetTotalMemory, 10), 0755)).To(Succeed())
				Expect(ioutil.WriteFile(memoryInfoPath, []byte(s), 0755)).To(Succeed())

				Expect(m.Execute()).To(Equal(map[string]string{
					"JAVA_TOOL_OPTIONS": "-XX:MaxDirectMemorySize=10M -Xmx522705K -XX:MaxMetaspaceSize=13870K -XX:ReservedCodeCacheSize=240M -Xss1M",
				}))
			})

			it("limits total memory to 1G if unable to determine total memory", func() {
				Expect(ioutil.WriteFile(memoryLimitPathV1, strconv.AppendInt([]byte{}, helper.UnsetTotalMemory, 10), 0755)).To(Succeed())

				Expect(m.Execute()).To(Equal(map[string]string{
					"JAVA_TOOL_OPTIONS": "-XX:MaxDirectMemorySize=10M -Xmx522705K -XX:MaxMetaspaceSize=13870K -XX:ReservedCodeCacheSize=240M -Xss1M",
				}))
			})

			it("limits total memory to 64T", func() {
				Expect(ioutil.WriteFile(memoryLimitPathV1, strconv.AppendInt([]byte{}, helper.MaxJVMSize+1, 10), 0755)).To(Succeed())

				Expect(m.Execute()).To(Equal(map[string]string{
					"JAVA_TOOL_OPTIONS": "-XX:MaxDirectMemorySize=10M -Xmx68718950865K -XX:MaxMetaspaceSize=13870K -XX:ReservedCodeCacheSize=240M -Xss1M",
				}))
			})

			it("limits total memory to container size if set", func() {
				Expect(ioutil.WriteFile(memoryLimitPathV1, strconv.AppendInt([]byte{}, 10*calc.Gibi, 10), 0755)).To(Succeed())

				Expect(m.Execute()).To(Equal(map[string]string{
					"JAVA_TOOL_OPTIONS": "-XX:MaxDirectMemorySize=10M -Xmx9959889K -XX:MaxMetaspaceSize=13870K -XX:ReservedCodeCacheSize=240M -Xss1M",
				}))
			})

			it("limits total memory to container size if V2 set", func() {
				Expect(ioutil.WriteFile(memoryLimitPathV2, strconv.AppendInt([]byte{}, 11*calc.Gibi, 10), 0755)).To(Succeed())

				Expect(m.Execute()).To(Equal(map[string]string{
					"JAVA_TOOL_OPTIONS": "-XX:MaxDirectMemorySize=10M -Xmx11008465K -XX:MaxMetaspaceSize=13870K -XX:ReservedCodeCacheSize=240M -Xss1M",
				}))
			})

			context("$JAVA_TOOL_OPTIONS", func() {
				it.Before(func() {
					Expect(os.Setenv("JAVA_TOOL_OPTIONS", "test-java-tool-options")).To(Succeed())
				})

				it.After(func() {
					Expect(os.Unsetenv("JAVA_TOOL_OPTIONS")).To(Succeed())
				})

				it("returns default options appended to existing $JAVA_TOOL_OPTIONS", func() {
					Expect(m.Execute()).To(Equal(map[string]string{
						"JAVA_TOOL_OPTIONS": "test-java-tool-options -XX:MaxDirectMemorySize=10M -Xmx522705K -XX:MaxMetaspaceSize=13870K -XX:ReservedCodeCacheSize=240M -Xss1M",
					}))
				})
			})

			context("$JAVA_TOOL_OPTIONS with agents", func() {
				it.Before(func() {
					Expect(os.Setenv("JAVA_TOOL_OPTIONS", fmt.Sprintf("-javaagent:%s", filepath.Join("../count/testdata", "stub-dependency.jar")))).To(Succeed())
				})

				it.After(func() {
					Expect(os.Unsetenv("JAVA_TOOL_OPTIONS")).To(Succeed())
				})

				it("counts classes of agent jars supplied via $JAVA_TOOL_OPTIONS", func() {
					c, err := m.CountAgentClasses(os.Getenv("JAVA_TOOL_OPTIONS"))
					Expect(err).NotTo(HaveOccurred())
					Expect(c).To(Equal(2))
					Expect(m.Execute()).To(Equal(map[string]string{
						"JAVA_TOOL_OPTIONS": fmt.Sprintf("-javaagent:%s -XX:MaxDirectMemorySize=10M -Xmx522705K -XX:MaxMetaspaceSize=13870K -XX:ReservedCodeCacheSize=240M -Xss1M", filepath.Join("../count/testdata", "stub-dependency.jar")),
					}))
				})

				it("skips counting classes if agent jar(s) supplied via $JAVA_TOOL_OPTIONS can't be found", func() {
					Expect(os.Setenv("JAVA_TOOL_OPTIONS", fmt.Sprintf("-javaagent:!abc -javaagent:%s", filepath.Join("../count/testdata", "stub-dependency.jar")))).To(Succeed())
					c, err := m.CountAgentClasses(os.Getenv("JAVA_TOOL_OPTIONS"))
					Expect(err).NotTo(HaveOccurred())
					Expect(c).To(Equal(2))
					Expect(m.Execute()).To(Equal(map[string]string{
						"JAVA_TOOL_OPTIONS": fmt.Sprintf("-javaagent:!abc -javaagent:%s -XX:MaxDirectMemorySize=10M -Xmx522705K -XX:MaxMetaspaceSize=13870K -XX:ReservedCodeCacheSize=240M -Xss1M", filepath.Join("../count/testdata", "stub-dependency.jar")),
					}))
				})

				it("skips counting agent classes if no agent jar(s) are supplied", func() {
					Expect(os.Setenv("JAVA_TOOL_OPTIONS", "")).To(Succeed())
					c, err := m.CountAgentClasses(os.Getenv("JAVA_TOOL_OPTIONS"))
					Expect(err).NotTo(HaveOccurred())
					Expect(c).To(Equal(0))
					Expect(m.Execute()).To(Equal(map[string]string{
						"JAVA_TOOL_OPTIONS": " -XX:MaxDirectMemorySize=10M -Xmx522705K -XX:MaxMetaspaceSize=13870K -XX:ReservedCodeCacheSize=240M -Xss1M",
					}))
				})

				it("does not change Metaspace if it has been user configured", func() {
					Expect(os.Setenv("JAVA_TOOL_OPTIONS", fmt.Sprintf("-XX:MaxMetaspaceSize=20000K -javaagent:%s", filepath.Join("../count/testdata", "stub-dependency.jar")))).To(Succeed())
					c, err := m.CountAgentClasses(os.Getenv("JAVA_TOOL_OPTIONS"))
					Expect(err).NotTo(HaveOccurred())
					Expect(c).To(Equal(2))
					Expect(m.Execute()).To(Equal(map[string]string{
						"JAVA_TOOL_OPTIONS": "-XX:MaxMetaspaceSize=20000K -javaagent:../count/testdata/stub-dependency.jar -XX:MaxDirectMemorySize=10M -Xmx516576K -XX:ReservedCodeCacheSize=240M -Xss1M",
					}))
				})
			})

			context("classpath", func() {
				var (
					classpathPath string
					b             []byte
				)

				it.Before(func() {
					var err error

					classpathPath, err = ioutil.TempDir("", "memory-calculator-classpath")
					Expect(err).NotTo(HaveOccurred())

					// a JAR with two classes, as counted by the count package
					b, err = os.ReadFile(filepath.Join("..", "count", "testdata", "stub-dependency.jar"))
					Expect(err).NotTo(HaveOccurred())
					Expect(os.WriteFile(filepath.Join(classpathPath, "bravo.jar"), b, 0755)).To(Succeed())

					// a directory with two loose classes
					Expect(os.MkdirAll(filepath.Join(classpathPath, "charlie"), 0755)).To(Succeed())
					for _, c := range []string{"delta.class", "echo.class"} {
						Expect(os.WriteFile(filepath.Join(classpathPath, "charlie", c), []byte{}, 0644)).To(Succeed())
					}
				})

				it.After(func() {
					Expect(os.RemoveAll(classpathPath)).To(Succeed())
				})

				context("$CLASSPATH", func() {
					it.After(func() {
						Expect(os.Unsetenv("CLASSPATH")).To(Succeed())
						Expect(os.Unsetenv("SECURITY_PROVIDERS_CLASSPATH")).To(Succeed())
					})

					it("counts the classes of the JARs and directories on the classpath", func() {
						Expect(os.Setenv("CLASSPATH", strings.Join([]string{
							filepath.Join(classpathPath, "bravo.jar"),
							filepath.Join(classpathPath, "charlie"),
						}, string(os.PathListSeparator)))).To(Succeed())

						c, err := m.CountClasspathClasses([]string{applicationPath})
						Expect(err).NotTo(HaveOccurred())
						Expect(c).To(Equal(4))
					})

					it("counts the classes of $SECURITY_PROVIDERS_CLASSPATH", func() {
						Expect(os.Setenv("SECURITY_PROVIDERS_CLASSPATH", filepath.Join(classpathPath, "bravo.jar"))).To(Succeed())

						c, err := m.CountClasspathClasses([]string{applicationPath})
						Expect(err).NotTo(HaveOccurred())
						Expect(c).To(Equal(2))
					})

					it("expands a wildcard entry to the JARs of its directory", func() {
						Expect(os.Setenv("CLASSPATH", filepath.Join(classpathPath, "*"))).To(Succeed())

						c, err := m.CountClasspathClasses([]string{applicationPath})
						Expect(err).NotTo(HaveOccurred())
						Expect(c).To(Equal(2))
					})

					it("counts an entry listed more than once only once", func() {
						jar := filepath.Join(classpathPath, "bravo.jar")
						Expect(os.Setenv("CLASSPATH", strings.Join([]string{jar, jar}, string(os.PathListSeparator)))).To(Succeed())

						c, err := m.CountClasspathClasses([]string{applicationPath})
						Expect(err).NotTo(HaveOccurred())
						Expect(c).To(Equal(2))
					})

					it("counts an entry contained in another entry only once", func() {
						Expect(os.Setenv("CLASSPATH", strings.Join([]string{
							classpathPath,
							filepath.Join(classpathPath, "bravo.jar"),
							filepath.Join(classpathPath, "charlie"),
						}, string(os.PathListSeparator)))).To(Succeed())

						c, err := m.CountClasspathClasses([]string{applicationPath})
						Expect(err).NotTo(HaveOccurred())
						Expect(c).To(Equal(4))
					})

					it("skips entries below $BPI_APPLICATION_PATH as they are counted with the application", func() {
						Expect(os.MkdirAll(filepath.Join(applicationPath, "WEB-INF"), 0755)).To(Succeed())
						for _, c := range []string{"foxtrot.class", "golf.class"} {
							Expect(os.WriteFile(filepath.Join(applicationPath, "WEB-INF", c), []byte{}, 0644)).To(Succeed())
						}

						Expect(os.Setenv("CLASSPATH", strings.Join([]string{
							applicationPath,
							filepath.Join(applicationPath, "WEB-INF"),
						}, string(os.PathListSeparator)))).To(Succeed())

						c, err := m.CountClasspathClasses([]string{applicationPath})
						Expect(err).NotTo(HaveOccurred())
						Expect(c).To(Equal(0))
					})

					it("counts a linked entry and the entry it points at only once", func() {
						// a servlet container commonly links the libraries of an instance
						link := filepath.Join(classpathPath, "charlie-link")
						Expect(os.Symlink(filepath.Join(classpathPath, "charlie"), link)).To(Succeed())

						Expect(os.Setenv("CLASSPATH", strings.Join([]string{
							link,
							filepath.Join(classpathPath, "charlie"),
						}, string(os.PathListSeparator)))).To(Succeed())

						c, err := m.CountClasspathClasses([]string{applicationPath})
						Expect(err).NotTo(HaveOccurred())
						Expect(c).To(Equal(2))
					})

					it("skips a directory which contains $BPI_APPLICATION_PATH", func() {
						parent := filepath.Dir(applicationPath)

						Expect(os.Setenv("CLASSPATH", parent)).To(Succeed())

						c, err := m.CountClasspathClasses([]string{applicationPath})
						Expect(err).NotTo(HaveOccurred())
						Expect(c).To(Equal(0), "walking the parent would count the application again")
					})

					it("ignores entries which are not there", func() {
						Expect(os.Setenv("CLASSPATH", strings.Join([]string{
							filepath.Join(classpathPath, "missing.jar"),
							filepath.Join(classpathPath, "bravo.jar"),
						}, string(os.PathListSeparator)))).To(Succeed())

						c, err := m.CountClasspathClasses([]string{applicationPath})
						Expect(err).NotTo(HaveOccurred())
						Expect(c).To(Equal(2))
					})

					it("counts the JARs of a wildcard entry whatever the case of their extension", func() {
						jars := filepath.Join(classpathPath, "upper")
						Expect(os.MkdirAll(jars, 0755)).To(Succeed())
						Expect(os.WriteFile(filepath.Join(jars, "foxtrot.JAR"), b, 0755)).To(Succeed())

						Expect(os.Setenv("CLASSPATH", filepath.Join(jars, "*"))).To(Succeed())

						c, err := m.CountClasspathClasses([]string{applicationPath})
						Expect(err).NotTo(HaveOccurred())
						Expect(c).To(Equal(2))
					})

					it("does not count a JAR which is both a -javaagent and on the classpath twice", func() {
						agent := filepath.Join(classpathPath, "bravo.jar")

						Expect(os.Setenv("JAVA_TOOL_OPTIONS", fmt.Sprintf("-javaagent:%s", agent))).To(Succeed())
						agentsOnly, err := m.Execute()
						Expect(err).NotTo(HaveOccurred())

						Expect(os.Setenv("JAVA_TOOL_OPTIONS", fmt.Sprintf("-javaagent:%s -cp %s", agent, agent))).To(Succeed())
						agentsAndClasspath, err := m.Execute()
						Expect(err).NotTo(HaveOccurred())

						// without the classpath term the agent alone must still have been counted, or the
						// comparison below would hold trivially
						c, err := m.CountAgentClasses(fmt.Sprintf("-javaagent:%s", agent))
						Expect(err).NotTo(HaveOccurred())
						Expect(c).To(Equal(2))

						metaspace := func(options string) string {
							return regexp.MustCompile(`-XX:MaxMetaspaceSize=\d+K`).FindString(options)
						}

						Expect(metaspace(agentsAndClasspath["JAVA_TOOL_OPTIONS"])).
							To(Equal(metaspace(agentsOnly["JAVA_TOOL_OPTIONS"])),
								"the agent JAR is reachable twice, but must be counted once")
					})

					it("counts no classes at all without a classpath", func() {
						c, err := m.CountClasspathClasses([]string{applicationPath})
						Expect(err).NotTo(HaveOccurred())
						Expect(c).To(Equal(0))
					})

					it("counts the classes of the classpath into the calculated memory configuration", func() {
						Expect(os.Setenv("CLASSPATH", strings.Join([]string{
							filepath.Join(classpathPath, "bravo.jar"),
							filepath.Join(classpathPath, "charlie"),
						}, string(os.PathListSeparator)))).To(Succeed())

						Expect(m.Execute()).To(Equal(map[string]string{
							"JAVA_TOOL_OPTIONS": "-XX:MaxDirectMemorySize=10M -Xmx522700K -XX:MaxMetaspaceSize=13875K -XX:ReservedCodeCacheSize=240M -Xss1M",
						}))
					})
				})

				context("$JAVA_TOOL_OPTIONS", func() {
					it.After(func() {
						Expect(os.Unsetenv("JAVA_TOOL_OPTIONS")).To(Succeed())
					})

					it("counts the classes of every spelling of the option", func() {
						for _, option := range []string{"-cp", "-CP", "-classpath", "-CLASSPATH", "--class-path", "--CLASS-PATH"} {
							c, err := m.CountClasspathClasses([]string{applicationPath}, fmt.Sprintf("%s %s", option, filepath.Join(classpathPath, "bravo.jar")))
							Expect(err).NotTo(HaveOccurred())
							Expect(c).To(Equal(2), option)
						}
					})

					it("counts the classes of -cp", func() {
						options := fmt.Sprintf("-cp %s%c%s", filepath.Join(classpathPath, "bravo.jar"), os.PathListSeparator, filepath.Join(classpathPath, "charlie"))

						c, err := m.CountClasspathClasses([]string{applicationPath}, options)
						Expect(err).NotTo(HaveOccurred())
						Expect(c).To(Equal(4))
					})

					it("counts the classes of -classpath quoted with a space", func() {
						c, err := m.CountClasspathClasses([]string{applicationPath}, fmt.Sprintf(`-classpath "%s" -XX:+PrintGCDetails`, filepath.Join(classpathPath, "charlie")))
						Expect(err).NotTo(HaveOccurred())
						Expect(c).To(Equal(2))
					})

					it("counts the classes of --class-path", func() {
						c, err := m.CountClasspathClasses([]string{applicationPath}, fmt.Sprintf("--class-path=%s", filepath.Join(classpathPath, "bravo.jar")))
						Expect(err).NotTo(HaveOccurred())
						Expect(c).To(Equal(2))
					})

					it("counts the classes of every given set of options", func() {
						c, err := m.CountClasspathClasses([]string{applicationPath}, fmt.Sprintf("-cp %s", filepath.Join(classpathPath, "bravo.jar")),
							fmt.Sprintf("-classpath %s", filepath.Join(classpathPath, "charlie")))
						Expect(err).NotTo(HaveOccurred())
						Expect(c).To(Equal(4))
					})

					it("counts the classpath of $JAVA_TOOL_OPTIONS into the calculated memory configuration", func() {
						Expect(os.Setenv("JAVA_TOOL_OPTIONS", fmt.Sprintf("-cp %s%c%s",
							filepath.Join(classpathPath, "bravo.jar"), os.PathListSeparator, filepath.Join(classpathPath, "charlie")))).To(Succeed())

						Expect(m.Execute()).To(Equal(map[string]string{
							"JAVA_TOOL_OPTIONS": fmt.Sprintf("-cp %s%c%s -XX:MaxDirectMemorySize=10M -Xmx522700K -XX:MaxMetaspaceSize=13875K -XX:ReservedCodeCacheSize=240M -Xss1M",
								filepath.Join(classpathPath, "bravo.jar"), os.PathListSeparator, filepath.Join(classpathPath, "charlie")),
						}))
					})

				})

				context("$JAVA_OPTS", func() {
					it.After(func() {
						Expect(os.Unsetenv("JAVA_OPTS")).To(Succeed())
					})

					it("counts the classpath of $JAVA_OPTS into the calculated memory configuration", func() {
						// an image may launch the application from $JAVA_OPTS without the java-opts helper
						Expect(os.Setenv("JAVA_OPTS", fmt.Sprintf("-classpath %s%c%s",
							filepath.Join(classpathPath, "bravo.jar"), os.PathListSeparator, filepath.Join(classpathPath, "charlie")))).To(Succeed())

						Expect(m.Execute()).To(Equal(map[string]string{
							"JAVA_TOOL_OPTIONS": "-XX:MaxDirectMemorySize=10M -Xmx522700K -XX:MaxMetaspaceSize=13875K -XX:ReservedCodeCacheSize=240M -Xss1M",
						}))
					})

					it("counts no classes for options without a classpath", func() {
						c, err := m.CountClasspathClasses([]string{applicationPath}, "-javaagent:/tmp/agent.jar -XX:+HeapDumpOnOutOfMemoryError")
						Expect(err).NotTo(HaveOccurred())
						Expect(c).To(Equal(0))
					})
				})
			})

			context("user configured", func() {
				it.Before(func() {
					Expect(os.Setenv("JAVA_TOOL_OPTIONS", "-XX:MaxDirectMemorySize=10M -Xmx522705K -XX:MaxMetaspaceSize=13870K -XX:ReservedCodeCacheSize=240M -Xss1M")).To(Succeed())
				})

				it.After(func() {
					Expect(os.Unsetenv("JAVA_TOOL_OPTIONS")).To(Succeed())
				})

				it("returns default options appended to existing $JAVA_TOOL_OPTIONS", func() {
					Expect(m.Execute()).To(Equal(map[string]string{
						"JAVA_TOOL_OPTIONS": "-XX:MaxDirectMemorySize=10M -Xmx522705K -XX:MaxMetaspaceSize=13870K -XX:ReservedCodeCacheSize=240M -Xss1M",
					}))
				})
			})
		})
	})
}
