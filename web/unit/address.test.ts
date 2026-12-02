import { expect, test } from "bun:test";
import { addressOf, joinHost, splitHost } from "../src/lib/address";
import type { Server } from "../src/lib/api";

const server = (type: string, hostname: string | undefined, address?: string) => ({ spec: { expose: { type, hostname } }, status: { address } }) as unknown as Server;

test("behind the router the address is its hostname, with the router's port", () => {
  expect(addressOf(server("Router", "new.example.org", "old.example.org"))).toBe("new.example.org");
  expect(addressOf(server("Router", "new.example.org", "old.example.org:25566"))).toBe("new.example.org:25566");
  expect(addressOf(server("Router", "new.example.org"))).toBe("new.example.org");
  expect(addressOf(server("Router", ""))).toBe("");
  // Elsewhere it is what the cluster gave it.
  expect(addressOf(server("NodePort", "pc.example.org", "pc.example.org:30123"))).toBe("pc.example.org:30123");
  expect(addressOf(server("LoadBalancer", "", "192.168.1.240"))).toBe("192.168.1.240");
  expect(addressOf(server("None", "", undefined))).toBe("");
});

test("a hostname splits at the longest of the organization's domains", () => {
  const domains = ["2cml.org", "play.2cml.org"];
  expect(splitHost("lobby.2cml.org", domains)).toEqual({ part: "lobby", domain: "2cml.org" });
  expect(splitHost("lobby.play.2cml.org", domains)).toEqual({ part: "lobby", domain: "play.2cml.org" });
  expect(splitHost("Lobby.2CML.org", domains)).toEqual({ part: "Lobby", domain: "2cml.org" });
  // Under none of them, or the domain itself: the whole name.
  expect(splitHost("lobby.example.com", domains)).toEqual({ part: "lobby.example.com", domain: "" });
  expect(splitHost("2cml.org", domains)).toEqual({ part: "2cml.org", domain: "" });
  // None yet: the first domain.
  expect(splitHost("", domains)).toEqual({ part: "", domain: "2cml.org" });
  expect(splitHost("", [])).toEqual({ part: "", domain: "" });
  expect(splitHost("survival.friends.play.test", [])).toEqual({ part: "survival.friends.play.test", domain: "" });
});

test("a name and a domain make a hostname, and a whole name typed is kept", () => {
  const domains = ["2cml.org", "example.net"];
  expect(joinHost("lobby", "2cml.org", domains)).toBe("lobby.2cml.org");
  expect(joinHost(" lobby ", "2cml.org", domains)).toBe("lobby.2cml.org");
  expect(joinHost("lobby.2cml.org", "2cml.org", domains)).toBe("lobby.2cml.org");
  expect(joinHost("lobby.example.net", "2cml.org", domains)).toBe("lobby.example.net");
  expect(joinHost("lobby.2cml.org.", "2cml.org", domains)).toBe("lobby.2cml.org");
  // One ending in a dot is whole, under the organization's domains or not.
  expect(joinHost("new.example.com.", "2cml.org", domains)).toBe("new.example.com");
  expect(joinHost("play.example.com", "", domains)).toBe("play.example.com");
  expect(joinHost("", "2cml.org", domains)).toBe("");
});
