import { createClient, FunctionDescriptor, FunctionHandler } from "../src";

// create the base client config
const config = {
  agentAddr: "127.0.0.1:19091",
  timeout: 30000,
  retryAttempts: 3,
};

// create the client
const client = createClient(config);

// define the game functions
const playerBanHandler: FunctionHandler = async (
  context: string,
  payload: string,
): Promise<string> => {
  console.log(`🚫 Player ban requested: ${payload}`);

  try {
    const data = JSON.parse(payload);
    const playerId = data.playerId;
    const reason = data.reason || "No reason provided";

    // simulated player-ban logic
    await new Promise((resolve) => setTimeout(resolve, 100));

    return JSON.stringify({
      status: "success",
      playerId: playerId,
      action: "banned",
      reason: reason,
      banned_at: new Date().toISOString(),
      expires_at: new Date(Date.now() + 24 * 60 * 60 * 1000).toISOString(), // unban after 24 hours
    });
  } catch (error) {
    return JSON.stringify({
      status: "error",
      message: "Invalid payload format",
      error: error instanceof Error ? error.message : "Unknown error",
    });
  }
};

const walletTransferHandler: FunctionHandler = async (
  context: string,
  payload: string,
): Promise<string> => {
  console.log(`💰 Wallet transfer requested: ${payload}`);

  try {
    const data = JSON.parse(payload);
    const { fromPlayerId, toPlayerId, amount, currency = "gold" } = data;

    // simulated transfer logic
    await new Promise((resolve) => setTimeout(resolve, 200));

    return JSON.stringify({
      status: "success",
      transaction_id: `tx_${Date.now()}_${Math.random().toString(36).substr(2, 9)}`,
      fromPlayerId,
      toPlayerId,
      amount: parseFloat(amount),
      currency,
      fee: parseFloat(amount) * 0.02, // 2% fee
      net_amount: parseFloat(amount) * 0.98,
      processed_at: new Date().toISOString(),
    });
  } catch (error) {
    return JSON.stringify({
      status: "error",
      message: "Transfer failed",
      error: error instanceof Error ? error.message : "Unknown error",
    });
  }
};

const shopBuyHandler: FunctionHandler = async (
  context: string,
  payload: string,
): Promise<string> => {
  console.log(`🛒 Shop purchase requested: ${payload}`);

  try {
    const data = JSON.parse(payload);
    const { playerId, itemId, quantity = 1 } = data;

    // simulated shop-purchase logic
    await new Promise((resolve) => setTimeout(resolve, 150));

    const items = {
      sword_001: { name: "Iron Sword", price: 100 },
      potion_001: { name: "Health Potion", price: 50 },
      armor_001: { name: "Leather Armor", price: 200 },
    };

    const item = items[itemId as keyof typeof items];
    if (!item) {
      return JSON.stringify({
        status: "error",
        message: "Item not found",
        itemId,
      });
    }

    const totalPrice = item.price * quantity;

    return JSON.stringify({
      status: "success",
      purchase_id: `pur_${Date.now()}_${Math.random().toString(36).substr(2, 9)}`,
      playerId,
      item: {
        id: itemId,
        name: item.name,
        quantity,
        unit_price: item.price,
        total_price: totalPrice,
      },
      purchased_at: new Date().toISOString(),
    });
  } catch (error) {
    return JSON.stringify({
      status: "error",
      message: "Purchase failed",
      error: error instanceof Error ? error.message : "Unknown error",
    });
  }
};

// define the function descriptors
const playerBanDescriptor: FunctionDescriptor = {
  id: "player.ban",
  version: "1.0.0",
  name: "Ban Player",
  description: "Ban a player from the game for a specified period",
  inputSchema: {
    type: "object",
    properties: {
      playerId: { type: "string" },
      reason: { type: "string" },
      duration_hours: { type: "number", default: 24 },
    },
    required: ["playerId"],
  },
};

const walletTransferDescriptor: FunctionDescriptor = {
  id: "wallet.transfer",
  version: "1.0.0",
  name: "Wallet Transfer",
  description: "Transfer currency between player wallets",
  inputSchema: {
    type: "object",
    properties: {
      fromPlayerId: { type: "string" },
      toPlayerId: { type: "string" },
      amount: { type: "number" },
      currency: { type: "string", default: "gold" },
    },
    required: ["fromPlayerId", "toPlayerId", "amount"],
  },
};

const shopBuyDescriptor: FunctionDescriptor = {
  id: "shop.buy",
  version: "1.0.0",
  name: "Shop Purchase",
  description: "Purchase items from the game shop",
  inputSchema: {
    type: "object",
    properties: {
      playerId: { type: "string" },
      itemId: { type: "string" },
      quantity: { type: "number", default: 1 },
    },
    required: ["playerId", "itemId"],
  },
};

async function main(): Promise<void> {
  console.log("🚀 Starting Croupier TypeScript SDK Demo");
  console.log("=========================================");
  console.log("📡 File transfer ready for server hot reload support");

  try {
    // note: the base client features are not fully implemented yet
    // this example shows how the future API will be used
    console.log(
      "⚠️ Basic client is a placeholder - implementation in progress",
    );

    // function registration example (to be implemented later)
    console.log("📝 Function registration interfaces defined:");
    console.log(`  - ${playerBanDescriptor.id}: ${playerBanDescriptor.name}`);
    console.log(
      `  - ${walletTransferDescriptor.id}: ${walletTransferDescriptor.name}`,
    );
    console.log(`  - ${shopBuyDescriptor.id}: ${shopBuyDescriptor.name}`);

    console.log("\n🎮 Demo completed - use gRPC client directly for now");
  } catch (error) {
    console.error("❌ Demo failed:", error);
    process.exit(1);
  }
}

// start the demo
main().catch((error) => {
  console.error("💥 Unhandled error:", error);
  process.exit(1);
});

export default main;
